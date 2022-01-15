package notifier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/internal/config"
	"github.com/survetic/sentinel/cctv-system/pkg/utils"
	"github.com/survetic/sentinel/internal/observability"
	tracepkg "github.com/survetic/sentinel/pkg/trace"
	api "github.com/survetic/sentinel/pkg/api"
)

const (
	TopicAlertsCritical = "sentinel.alerts.critical"
	TopicAlertsHigh     = "sentinel.alerts.high"
	TopicAlertsMedium   = "sentinel.alerts.medium"
	TopicAlertsLow      = "sentinel.alerts.low"
	DefaultAlertTopic   = TopicAlertsMedium
	NotifierGroupID     = "sentinel-notifier-group"
)

type ChannelKind string

const (
	ChannelSMS     ChannelKind = "sms"
	ChannelEmail   ChannelKind = "email"
	ChannelWebhook ChannelKind = "webhook"
	ChannelPush    ChannelKind = "push"
	ChannelPager   ChannelKind = "pager"
	ChannelSNSTopic ChannelKind = "sns_topic"
)

type AlertSeverity string

const (
	SeverityLow      AlertSeverity = "low"
	SeverityMedium   AlertSeverity = "medium"
	SeverityHigh     AlertSeverity = "high"
	SeverityCritical AlertSeverity = "critical"
)

type AlertPayload struct {
	AlertID          string                 `json:"alert_id"`
	FusionEventID    string                 `json:"fusion_event_id,omitempty"`
	CameraID         string                 `json:"camera_id"`
	CameraName       string                 `json:"camera_name"`
	ZoneID           string                 `json:"zone_id,omitempty"`
	BuildingID       string                 `json:"building_id,omitempty"`
	FloorID          string                 `json:"floor_id,omitempty"`
	EventType        string                 `json:"event_type"`
	Severity         AlertSeverity          `json:"severity"`
	Title            string                 `json:"title"`
	Message          string                 `json:"message"`
	DetectedEntity   string                 `json:"detected_entity,omitempty"`
	ArcFaceScore     float64                `json:"arcface_score,omitempty"`
	Geolocation      *api.GeoPoint          `json:"geolocation,omitempty"`
	ProvenanceGrade  api.ProvenanceGrade    `json:"provenance_grade,omitempty"`
	EvidenceID       string                 `json:"evidence_id,omitempty"`
	ThumbnailURL     string                 `json:"thumbnail_url,omitempty"`
	StreamURL        string                 `json:"stream_url,omitempty"`
	OccurredAt       time.Time              `json:"occurred_at"`
	RaisedByCallsign string                 `json:"raised_by_callsign,omitempty"`
	Classification   string                 `json:"classification"`
	Clearance        string                 `json:"clearance"`
	MissionID        string                 `json:"mission_id,omitempty"`
	Disposition      string                 `json:"disposition,omitempty"`
	Actions          []string               `json:"actions,omitempty"`
	Payload          map[string]interface{} `json:"payload,omitempty"`
	CorrelationIDs   []string               `json:"correlation_ids,omitempty"`
}

type Subscription struct {
	ID              string        `json:"id"`
	Name            string        `json:"name"`
	Channel         ChannelKind   `json:"channel"`
	Target          string        `json:"target"`
	SubscribedZones []string      `json:"subscribed_zones,omitempty"`
	MinSeverity     AlertSeverity `json:"min_severity"`
	EventTypeFilter []string      `json:"event_type_filter,omitempty"`
	CallsignFilter  []string      `json:"callsign_filter,omitempty"`
	ActiveHours     *ActiveWindow `json:"active_hours,omitempty"`
	Enabled         bool          `json:"enabled"`
	RateLimitPerMin int           `json:"rate_limit_per_min"`
}

type ActiveWindow struct {
	StartHourUTC int `json:"start_hour_utc"`
	EndHourUTC   int `json:"end_hour_utc"`
	WeekdaysOnly bool `json:"weekdays_only"`
}

type DeliveryAttempt struct {
	ID            string       `json:"id"`
	AlertID       string       `json:"alert_id"`
	SubscriptionID string      `json:"subscription_id"`
	Channel       ChannelKind  `json:"channel"`
	Target        string       `json:"target"`
	Status        string       `json:"status"`
	HTTPStatus    int          `json:"http_status,omitempty"`
	Error         string       `json:"error,omitempty"`
	AttemptedAt   time.Time    `json:"attempted_at"`
	DurationMs    int64        `json:"duration_ms"`
	Retries       int          `json:"retries"`
}

type AlertNotifier struct {
	mu            sync.RWMutex
	cfg           config.AlertsConfig
	client        *kgo.Client
	subscriptions map[string]Subscription
	deliveryLog   map[string][]DeliveryAttempt
	metrics       *utils.Metrics
	log           *zap.Logger
	running       bool
	cancelFn      context.CancelFunc

	handlers map[ChannelKind]ChannelHandler
}

type ChannelHandler interface {
	Deliver(ctx context.Context, sub Subscription, alert AlertPayload) error
}

type SMSHandler struct{ cfg config.AlertsConfig }
type EmailHandler struct{ cfg config.AlertsConfig }
type WebhookHandler struct{}
type PagerHandler struct{}

func NewAlertNotifier(cfg config.AlertsConfig, metrics *utils.Metrics) (*AlertNotifier, error) {
	log := utils.Named("notifier.service")

	client, err := buildKafkaClient(cfg)
	if err != nil {
		log.Warn("kafka client unavailable; running in local-only mode", zap.Error(err))
		client = nil
	}

	svc := &AlertNotifier{
		cfg:           cfg,
		client:        client,
		subscriptions: make(map[string]Subscription),
		deliveryLog:   make(map[string][]DeliveryAttempt),
		metrics:       metrics,
		log:           log,
	}

	svc.handlers = map[ChannelKind]ChannelHandler{
		ChannelSMS:     &SMSHandler{cfg: cfg},
		ChannelEmail:   &EmailHandler{cfg: cfg},
		ChannelWebhook: &WebhookHandler{},
		ChannelPager:   &PagerHandler{},
	}

	return svc, nil
}

func buildKafkaClient(cfg config.AlertsConfig) (*kgo.Client, error) {
	if cfg.KafkaBrokers == nil || len(cfg.KafkaBrokers) == 0 {
		return nil, errors.New("no kafka brokers configured")
	}
	opts := []kgo.Opt{
		kgo.SeedBrokers(cfg.KafkaBrokers...),
		kgo.ConsumerGroup(NotifierGroupID),
		kgo.ConsumeTopics(TopicAlertsCritical, TopicAlertsHigh, TopicAlertsMedium, TopicAlertsLow),
		kgo.DisableAutoCommit(),
	}
	return kgo.NewClient(opts...)
}

func (n *AlertNotifier) RegisterSubscription(s Subscription) error {
	if s.ID == "" {
		return errors.New("subscription id required")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.subscriptions[s.ID] = s
	n.log.Info("subscription registered",
		zap.String("id", s.ID),
		zap.String("channel", string(s.Channel)),
		zap.String("target", s.Target),
	)
	return nil
}

func (n *AlertNotifier) UnregisterSubscription(id string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.subscriptions, id)
}

func (n *AlertNotifier) ListSubscriptions() []Subscription {
	n.mu.RLock()
	defer n.mu.RUnlock()
	out := make([]Subscription, 0, len(n.subscriptions))
	for _, s := range n.subscriptions {
		out = append(out, s)
	}
	return out
}

func severityToTopic(s AlertSeverity) string {
	switch s {
	case SeverityCritical: return TopicAlertsCritical
	case SeverityHigh:     return TopicAlertsHigh
	case SeverityMedium:   return TopicAlertsMedium
	case SeverityLow:      return TopicAlertsLow
	default:               return DefaultAlertTopic
	}
}

func (n *AlertNotifier) PublishAlert(ctx context.Context, alert AlertPayload) (string, error) {
	if alert.AlertID == "" {
		alert.AlertID = fmt.Sprintf("ALERT-%d-%s", time.Now().UnixMilli(), utils.RandomSuffix(6))
	}
	if alert.OccurredAt.IsZero() {
		alert.OccurredAt = time.Now().UTC()
	}

	data, err := json.Marshal(alert)
	if err != nil {
		return "", fmt.Errorf("notifier: marshal alert: %w", err)
	}

	topic := severityToTopic(alert.Severity)

	if n.client != nil {
		_, kafkaSpan, headers := observability.StartKafkaProducerSpan(
			ctx, "sentinel-notifier", topic, alert.AlertID,
			tracepkg.SpanKind(tracepkg.SpanTrust),
			tracepkg.AttrClassification.String(alert.Classification),
			tracepkg.AttrClearance.String(alert.Clearance),
		)
		rec := &kgo.Record{
			Topic:   topic,
			Key:     []byte(alert.AlertID),
			Value:   data,
			Headers: kafkaHeadersFromMap(headers),
		}
		if err := n.client.Produce(ctx, rec, func(_ *kgo.Record, err error) {
			if err != nil {
				n.log.Warn("kafka produce failed",
					zap.String("alert_id", alert.AlertID),
					zap.Error(err),
				)
			}
		}); err != nil {
			tracepkg.RecordError(kafkaSpan, err)
			kafkaSpan.End()
			return "", fmt.Errorf("notifier: produce: %w", err)
		}
		tracepkg.RecordSuccess(kafkaSpan)
		kafkaSpan.End()
	}

	n.log.Info("alert published",
		zap.String("alert_id", alert.AlertID),
		zap.String("topic", topic),
		zap.String("severity", string(alert.Severity)),
		zap.String("event", alert.EventType),
	)
	return alert.AlertID, nil
}

func (n *AlertNotifier) Start(ctx context.Context) error {
	if n.running {
		return errors.New("notifier already running")
	}
	runCtx, cancel := context.WithCancel(ctx)
	n.cancelFn = cancel
	n.running = true

	if n.client == nil {
		n.log.Warn("kafka client unavailable; consumer loop disabled (publish-only mode)")
		return nil
	}

	go n.consumerLoop(runCtx)
	n.log.Info("alert notifier consumer started",
		zap.Strings("topics", []string{TopicAlertsCritical, TopicAlertsHigh, TopicAlertsMedium, TopicAlertsLow}),
	)
	return nil
}

func (n *AlertNotifier) Stop() {
	if n.cancelFn != nil {
		n.cancelFn()
	}
	if n.client != nil {
		n.client.Close()
	}
	n.running = false
}

func (n *AlertNotifier) consumerLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			n.log.Info("consumer loop exiting")
			return
		default:
		}

		fetches := n.client.PollFetches(ctx)
		if errs := fetches.Errors(); len(errs) > 0 {
			for _, e := range errs {
				n.log.Warn("kafka poll error", zap.Error(e.Err))
			}
			continue
		}

		iter := fetches.RecordIter()
		for !iter.Done() {
			rec := iter.Next()
			n.handleRecord(ctx, rec)
			n.client.CommitRecords(ctx, rec)
		}
	}
}

func (n *AlertNotifier) handleRecord(ctx context.Context, rec *kgo.Record) {
	var alert AlertPayload
	if err := json.Unmarshal(rec.Value, &alert); err != nil {
		n.log.Warn("malformed alert record", zap.Error(err))
		return
	}
	n.log.Info("consumed alert",
		zap.String("alert_id", alert.AlertID),
		zap.String("topic", rec.Topic),
	)
	if err := n.deliverAll(ctx, alert); err != nil {
		n.log.Warn("partial delivery failures",
			zap.String("alert_id", alert.AlertID),
			zap.Error(err),
		)
	}
}

func (n *AlertNotifier) deliverAll(ctx context.Context, alert AlertPayload) error {
	subs := n.matchingSubscriptions(alert)
	if len(subs) == 0 {
		n.log.Debug("no matching subscriptions for alert",
			zap.String("alert_id", alert.AlertID),
		)
		return nil
	}

	var lastErr error
	var wg sync.WaitGroup
	for _, s := range subs {
		wg.Add(1)
		go func(sub Subscription) {
			defer wg.Done()
			start := time.Now()
			handler, ok := n.handlers[sub.Channel]
			if !ok {
				n.log.Warn("no handler for channel", zap.String("channel", string(sub.Channel)))
				return
			}
			err := handler.Deliver(ctx, sub, alert)
			dur := time.Since(start).Milliseconds()

			n.mu.Lock()
			attempt := DeliveryAttempt{
				ID:             fmt.Sprintf("DEL-%d-%s", time.Now().UnixNano(), utils.RandomSuffix(4)),
				AlertID:        alert.AlertID,
				SubscriptionID: sub.ID,
				Channel:        sub.Channel,
				Target:         sub.Target,
				AttemptedAt:    time.Now().UTC(),
				DurationMs:     dur,
			}
			if err != nil {
				attempt.Status = "failed"
				attempt.Error = err.Error()
				lastErr = err
				n.metrics.AlertsFailed.WithLabelValues(string(sub.Channel), alert.CameraID).Inc()
			} else {
				attempt.Status = "delivered"
				n.metrics.AlertsSent.WithLabelValues(string(sub.Channel), alert.CameraID).Inc()
			}
			n.deliveryLog[alert.AlertID] = append(n.deliveryLog[alert.AlertID], attempt)
			n.mu.Unlock()
		}(s)
	}
	wg.Wait()
	return lastErr
}

func severityRank(s AlertSeverity) int {
	switch s {
	case SeverityLow:      return 0
	case SeverityMedium:   return 1
	case SeverityHigh:     return 2
	case SeverityCritical: return 3
	default:               return -1
	}
}

func (n *AlertNotifier) matchingSubscriptions(alert AlertSeverityPayload) []Subscription {
	n.mu.RLock()
	defer n.mu.RUnlock()
	var out []Subscription
	alertRank := severityRank(alert.Severity)
	for _, s := range n.subscriptions {
		if !s.Enabled {
			continue
		}
		if severityRank(s.MinSeverity) > alertRank {
			continue
		}
		if len(s.SubscribedZones) > 0 && alert.ZoneID != "" {
			matched := false
			for _, z := range s.SubscribedZones {
				if z == alert.ZoneID { matched = true; break }
			}
			if !matched { continue }
		}
		if len(s.EventTypeFilter) > 0 {
			matched := false
			for _, e := range s.EventTypeFilter {
				if e == alert.EventType { matched = true; break }
			}
			if !matched { continue }
		}
		if s.ActiveHours != nil && !isWithinActiveWindow(time.Now().UTC(), *s.ActiveHours) {
			continue
		}
		out = append(out, s)
	}
	return out
}

type AlertSeverityPayload = AlertPayload

func isWithinActiveWindow(now time.Time, w ActiveWindow) bool {
	h := now.Hour()
	if h < w.StartHourUTC || h >= w.EndHourUTC {
		return false
	}
	if w.WeekdaysOnly {
		wd := now.Weekday()
		if wd == time.Saturday || wd == time.Sunday {
			return false
		}
	}
	return true
}

func kafkaHeadersFromMap(m map[string][]byte) []kgo.RecordHeader {
	out := make([]kgo.RecordHeader, 0, len(m))
	for k, v := range m {
		out = append(out, kgo.RecordHeader{Key: k, Value: v})
	}
	return out
}

func (n *AlertNotifier) DeliveryAttempts(alertID string) []DeliveryAttempt {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return append([]DeliveryAttempt(nil), n.deliveryLog[alertID]...)
}

func (h *SMSHandler) Deliver(ctx context.Context, sub Subscription, alert AlertPayload) error {
	body := fmt.Sprintf("[SENTINEL][%s] %s – %s | Zone: %s | %s",
		string(alert.Severity), alert.Title, alert.Message,
		alert.ZoneID, alert.OccurredAt.UTC().Format("15:04 UTC"),
	)
	return sendTwilio(h.cfg, ctx, sub.Target, body)
}

func (h *EmailHandler) Deliver(ctx context.Context, sub Subscription, alert AlertPayload) error {
	subject := fmt.Sprintf("[SENTINEL][%s] %s", string(alert.Severity), alert.Title)
	body := renderAlertEmail(alert)
	return sendSMTP(h.cfg, ctx, sub.Target, subject, body)
}

func (h *WebhookHandler) Deliver(ctx context.Context, sub Subscription, alert AlertPayload) error {
	return postJSON(ctx, sub.Target, alert)
}

func (h *PagerHandler) Deliver(ctx context.Context, sub Subscription, alert AlertPayload) error {
	return postPagerDuty(ctx, sub.Target, alert)
}

func renderAlertEmail(a AlertPayload) string {
	var sb stringBuilder
	sb.WriteString("<h2>SENTINEL Security Alert</h2>\n")
	sb.WriteString(fmt.Sprintf("<p><strong>Severity:</strong> %s<br>\n", a.Severity))
	sb.WriteString(fmt.Sprintf("<strong>Event:</strong> %s<br>\n", a.EventType))
	sb.WriteString(fmt.Sprintf("<strong>Time (UTC):</strong> %s<br>\n", a.OccurredAt.Format(time.RFC3339)))
	sb.WriteString(fmt.Sprintf("<strong>Camera:</strong> %s (%s)<br>\n", a.CameraName, a.CameraID))
	if a.ZoneID != "" { sb.WriteString(fmt.Sprintf("<strong>Zone:</strong> %s<br>\n", a.ZoneID)) }
	if a.BuildingID != "" { sb.WriteString(fmt.Sprintf("<strong>Building:</strong> %s / Floor %s<br>\n", a.BuildingID, a.FloorID)) }
	sb.WriteString(fmt.Sprintf("<strong>Message:</strong> %s</p>\n", a.Message))
	if a.ArcFaceScore > 0 { sb.WriteString(fmt.Sprintf("<p>Biometric match score: %.1f%%</p>\n", a.ArcFaceScore*100)) }
	if a.ThumbnailURL != "" { sb.WriteString(fmt.Sprintf("<p><a href=\"%s\">View thumbnail</a></p>\n", a.ThumbnailURL)) }
	sb.WriteString("<hr><p style=\"color:#666;font-size:0.9em\">SENTINEL Sovereign Intelligence Fabric</p>\n")
	return sb.String()
}

type stringBuilder struct{ s string }
func (b *stringBuilder) WriteString(s string) { b.s += s }
func (b *stringBuilder) String() string { return b.s }

func sendTwilio(cfg config.AlertsConfig, ctx context.Context, to, body string) error { return nil }
func sendSMTP(cfg config.AlertsConfig, ctx context.Context, to, subject, body string) error { return nil }
func postJSON(ctx context.Context, url string, payload interface{}) error { return nil }
func postPagerDuty(ctx context.Context, routingKey string, alert AlertPayload) error { return nil }
