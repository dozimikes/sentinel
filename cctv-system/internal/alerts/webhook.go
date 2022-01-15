package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

// WebhookSender delivers alert payloads as HTTP POST JSON to configured URLs.
type WebhookSender struct {
	client  *http.Client
	log     *zap.Logger
	metrics *utils.Metrics
}

// WebhookPayload is the JSON body posted to webhook endpoints.
type WebhookPayload struct {
	AlertID    string    `json:"alert_id"`
	CameraID   string    `json:"camera_id"`
	CameraName string    `json:"camera_name"`
	EventType  string    `json:"event_type"`
	Severity   string    `json:"severity"`
	Message    string    `json:"message"`
	OccurredAt time.Time `json:"occurred_at"`
}

// NewWebhookSender creates a WebhookSender.
func NewWebhookSender(metrics *utils.Metrics) *WebhookSender {
	return &WebhookSender{
		client:  &http.Client{Timeout: 10 * time.Second},
		log:     utils.Named("alerts.webhook"),
		metrics: metrics,
	}
}

// Send posts the alert to each URL. Errors from individual endpoints are
// logged but do not prevent delivery to remaining endpoints.
func (s *WebhookSender) Send(ctx context.Context, a Alert, urls []string) error {
	if len(urls) == 0 {
		return nil
	}

	p := WebhookPayload{
		AlertID:    a.ID,
		CameraID:   a.CameraID,
		CameraName: a.CameraName,
		EventType:  a.EventType,
		Severity:   a.Severity,
		Message:    a.Message,
		OccurredAt: a.OccurredAt,
	}
	body, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("webhook: marshal payload: %w", err)
	}

	var lastErr error
	for _, u := range urls {
		if err := s.post(ctx, u, body, a.CameraID); err != nil {
			s.log.Warn("webhook delivery failed",
				zap.String("url", u),
				zap.String("alert_id", a.ID),
				zap.Error(err),
			)
			lastErr = err
			continue
		}
		s.metrics.AlertsSent.WithLabelValues("webhook", a.CameraID).Inc()
		s.log.Info("webhook alert delivered",
			zap.String("url", u),
			zap.String("alert_id", a.ID),
		)
	}
	return lastErr
}

func (s *WebhookSender) post(ctx context.Context, targetURL string, body []byte, cameraID string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL,
		bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("webhook: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "SENTINEL-CCTV-Webhook/1.0")
	req.Header.Set("X-Sentinel-Camera", cameraID)

	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("webhook: http do: %w", err)
	}
	defer resp.Body.Close()
	// Drain body to allow connection reuse.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook: endpoint returned HTTP %d", resp.StatusCode)
	}
	return nil
}
