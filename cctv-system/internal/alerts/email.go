// Package alerts implements multi-channel alert delivery.
package alerts

import (
	"context"
	"fmt"
	"net/smtp"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/internal/config"
	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

// Alert is the canonical alert payload shared by all channels.
type Alert struct {
	ID         string
	CameraID   string
	CameraName string
	EventType  string
	Severity   string
	Message    string
	OccurredAt time.Time
}

// EmailSender sends alert notifications via SMTP.
type EmailSender struct {
	cfg     config.AlertsConfig
	log     *zap.Logger
	metrics *utils.Metrics
}

// NewEmailSender creates an EmailSender.
func NewEmailSender(cfg config.AlertsConfig, metrics *utils.Metrics) *EmailSender {
	return &EmailSender{cfg: cfg, log: utils.Named("alerts.email"), metrics: metrics}
}

// Send delivers an alert email to the given recipient addresses.
// It is a no-op when SMTP is not configured.
func (s *EmailSender) Send(ctx context.Context, a Alert, recipients []string) error {
	if s.cfg.SMTPHost == "" {
		s.log.Debug("email not configured; skipping", zap.String("alert_id", a.ID))
		return nil
	}
	if len(recipients) == 0 {
		return fmt.Errorf("email: no recipients for alert %s", a.ID)
	}

	subject := fmt.Sprintf("[SENTINEL][%s] %s – Camera %s",
		strings.ToUpper(a.Severity), a.EventType, a.CameraName)
	msg := buildMIMEMessage(s.cfg.SMTPFrom, recipients, subject, buildEmailBody(a))

	addr := fmt.Sprintf("%s:%d", s.cfg.SMTPHost, s.cfg.SMTPPort)
	auth := smtp.PlainAuth("", s.cfg.SMTPUser, s.cfg.SMTPPassword, s.cfg.SMTPHost)

	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- smtp.SendMail(addr, auth, s.cfg.SMTPFrom, recipients, []byte(msg))
	}()

	select {
	case <-dialCtx.Done():
		return fmt.Errorf("email: send timeout for alert %s", a.ID)
	case err := <-errCh:
		if err != nil {
			// Do NOT increment AlertsSent on failure.
			return fmt.Errorf("email: send alert %s: %w", a.ID, err)
		}
	}

	// Only increment after confirmed delivery.
	s.metrics.AlertsSent.WithLabelValues("email", a.CameraID).Inc()
	s.log.Info("email alert sent",
		zap.String("alert_id", a.ID),
		zap.Strings("recipients", recipients),
	)
	return nil
}

func buildEmailBody(a Alert) string {
	var sb strings.Builder
	sb.WriteString("SENTINEL CCTV Alert\n")
	sb.WriteString(strings.Repeat("=", 40) + "\n\n")
	fmt.Fprintf(&sb, "Alert ID:    %s\n", a.ID)
	fmt.Fprintf(&sb, "Camera:      %s (%s)\n", a.CameraName, a.CameraID)
	fmt.Fprintf(&sb, "Event:       %s\n", a.EventType)
	fmt.Fprintf(&sb, "Severity:    %s\n", strings.ToUpper(a.Severity))
	fmt.Fprintf(&sb, "Occurred at: %s\n\n", a.OccurredAt.UTC().Format(time.RFC3339))
	sb.WriteString(a.Message)
	sb.WriteString("\n\n-- SENTINEL CCTV System\n")
	return sb.String()
}

func buildMIMEMessage(from string, to []string, subject, body string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "From: %s\r\n", from)
	fmt.Fprintf(&sb, "To: %s\r\n", strings.Join(to, ", "))
	fmt.Fprintf(&sb, "Subject: %s\r\n", subject)
	sb.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n")
	sb.WriteString(body)
	return sb.String()
}
