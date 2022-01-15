package alerts

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/internal/config"
	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

// SMSSender sends SMS alerts via the Twilio Messages API.
type SMSSender struct {
	cfg     config.AlertsConfig
	client  *http.Client
	log     *zap.Logger
	metrics *utils.Metrics
}

// NewSMSSender creates an SMSSender.
func NewSMSSender(cfg config.AlertsConfig, metrics *utils.Metrics) *SMSSender {
	return &SMSSender{
		cfg:     cfg,
		client:  &http.Client{Timeout: 10 * time.Second},
		log:     utils.Named("alerts.sms"),
		metrics: metrics,
	}
}

// Send delivers an SMS alert to the given E.164 phone number recipients.
// It is a no-op when Twilio credentials are not configured.
func (s *SMSSender) Send(ctx context.Context, a Alert, recipients []string) error {
	if s.cfg.TwilioSID == "" || s.cfg.TwilioToken == "" {
		s.log.Debug("Twilio not configured; skipping SMS alert",
			zap.String("alert_id", a.ID))
		return nil
	}
	if len(recipients) == 0 {
		return fmt.Errorf("sms: no recipients for alert %s", a.ID)
	}

	body := fmt.Sprintf("[SENTINEL][%s] %s on camera %s at %s",
		strings.ToUpper(a.Severity),
		a.EventType,
		a.CameraName,
		a.OccurredAt.UTC().Format("15:04:05 UTC"),
	)

	var lastErr error
	for _, to := range recipients {
		if err := s.sendOne(ctx, to, body); err != nil {
			s.log.Warn("sms send failed",
				zap.String("to", to),
				zap.String("alert_id", a.ID),
				zap.Error(err),
			)
			lastErr = err
			continue
		}
		s.metrics.AlertsSent.WithLabelValues("sms", a.CameraID).Inc()
		s.log.Info("SMS alert sent",
			zap.String("alert_id", a.ID),
			zap.String("to", to),
		)
	}
	return lastErr
}

// sendOne sends a single SMS via the Twilio REST API.
func (s *SMSSender) sendOne(ctx context.Context, to, body string) error {
	apiURL := fmt.Sprintf(
		"https://api.twilio.com/2010-04-01/Accounts/%s/Messages.json",
		s.cfg.TwilioSID,
	)

	formData := url.Values{
		"To":   {to},
		"From": {s.cfg.TwilioFrom},
		"Body": {body},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL,
		strings.NewReader(formData.Encode()))
	if err != nil {
		return fmt.Errorf("sms: build request: %w", err)
	}
	req.SetBasicAuth(s.cfg.TwilioSID, s.cfg.TwilioToken)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("sms: http do: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("sms: twilio HTTP %d: %s", resp.StatusCode, string(b))
	}
	return nil
}
