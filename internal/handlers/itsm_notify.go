package handlers

// ITSM phase 6: notification channels. Ticket events (created, status
// changed, new comment) are pushed to the channels enabled in the module
// configuration (GET/PUT /itsm/config):
//
//   - email  — the ticket requester's address, via the instance SMTP
//     settings (itsmEmailSender, wired in server.go from the shared
//     NotificationSMTPSender). Skipped when SMTP is not configured.
//   - teams  — incoming-webhook POST (Office 365 connector / Power
//     Automate shape: {"text": "..."}).
//   - slack  — incoming-webhook POST ({"text": "..."}).
//
// Teams and Slack share the same simple payload; both accept {"text": ...}.
// The webhook URLs are secrets: stored in system_settings, never serialized
// by the config endpoints (presence flags only, like the StepFlow token).
//
// Delivery is best-effort and synchronous (bounded per channel): a failing
// channel is logged and skipped, never fails the ticket operation. The test
// endpoint POST /itsm/notifications/test exercises every enabled channel
// and reports the per-channel outcome.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"windshift/internal/models"
)

const itsmNotifyWebhookTimeout = 5 * time.Second

// itsmEmailSender is the narrow SMTP surface the notifier needs; satisfied
// by *smtp.NotificationSMTPSender.
type itsmEmailSender interface {
	IsSMTPConfigured() bool
	SendCustomEmail(toEmail, subject, htmlBody, textBody string) error
}

// SetEmailSender wires the SMTP sender used by the email notification
// channel (server.go). Without it the channel reports "smtp not configured".
func (h *ITSMHandler) SetEmailSender(s itsmEmailSender) { h.emailSender = s }

// itsmNotifyEvent dispatches one ticket event to every enabled channel.
// detail carries the event-specific line (status transition, comment body);
// author names the comment poster (comment_added only).
func (h *ITSMHandler) itsmNotifyEvent(ctx context.Context, event string, ticket *models.ITSMTicket, detail, author string) {
	cfg, err := h.itsmLoadConfig(ctx)
	if err != nil {
		slog.Warn("itsm notify: config load failed", "ticket_id", ticket.ID, "error", err)
		return
	}
	ref := itsmTicketReference(ticket.ID)
	subject, summary := itsmNotifyText(ref, ticket, event, detail, author)

	if cfg.NotifyEmailEnabled && ticket.RequesterEmail != "" {
		if h.emailSender == nil || !h.emailSender.IsSMTPConfigured() {
			slog.Debug("itsm notify: email channel enabled but SMTP not configured", "ticket_id", ticket.ID)
		} else {
			body := "<p>" + html.EscapeString(summary) + "</p>"
			if err := h.emailSender.SendCustomEmail(ticket.RequesterEmail, subject, body, summary); err != nil {
				slog.Warn("itsm notify: email delivery failed", "ticket_id", ticket.ID, "error", err)
			}
		}
	}
	if cfg.NotifyTeamsEnabled {
		if cfg.NotifyTeamsWebhook == "" {
			slog.Debug("itsm notify: teams channel enabled but webhook not configured", "ticket_id", ticket.ID)
		} else if err := postITSMChannelWebhook(ctx, cfg.NotifyTeamsWebhook, summary); err != nil {
			slog.Warn("itsm notify: teams delivery failed", "ticket_id", ticket.ID, "error", err)
		}
	}
	if cfg.NotifySlackEnabled {
		if cfg.NotifySlackWebhook == "" {
			slog.Debug("itsm notify: slack channel enabled but webhook not configured", "ticket_id", ticket.ID)
		} else if err := postITSMChannelWebhook(ctx, cfg.NotifySlackWebhook, summary); err != nil {
			slog.Warn("itsm notify: slack delivery failed", "ticket_id", ticket.ID, "error", err)
		}
	}
}

// itsmNotifyText builds the subject line and plain-text summary for an event.
func itsmNotifyText(ref string, ticket *models.ITSMTicket, event, detail, author string) (subject, summary string) {
	switch event {
	case "created":
		subject = fmt.Sprintf("Windshift ITSM %s created — %s", ref, ticket.Title)
		summary = fmt.Sprintf("%s created by %s\nType: %s\nPriority: %s\nRequester: %s",
			ref, ticket.RequesterName, ticket.TicketTypeName, ticket.Priority, ticket.RequesterEmail)
	case "status_changed":
		subject = fmt.Sprintf("Windshift ITSM %s — %s", ref, detail)
		summary = fmt.Sprintf("%s status: %s\nTitle: %s\nPriority: %s", ref, detail, ticket.Title, ticket.Priority)
	case "comment_added":
		subject = fmt.Sprintf("Windshift ITSM %s — new comment", ref)
		summary = fmt.Sprintf("%s new comment from %s\nTitle: %s\n\n%s", ref, author, ticket.Title, detail)
	default:
		subject = fmt.Sprintf("Windshift ITSM %s — %s", ref, event)
		summary = fmt.Sprintf("%s: %s", ref, detail)
	}
	return subject, summary
}

// postITSMChannelWebhook POSTs the shared {"text": ...} payload accepted by
// Teams incoming webhooks and Slack incoming webhooks.
func postITSMChannelWebhook(ctx context.Context, webhookURL, summary string) error {
	body, err := json.Marshal(map[string]string{"text": summary})
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, itsmNotifyWebhookTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, webhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook answered %s", resp.Status)
	}
	return nil
}

// TestNotifications exercises every ENABLED channel with a test message and
// reports the per-channel outcome (itsm.manage at route level). Disabled
// channels are omitted from the results map. The email test goes to the
// caller's own address.
func (h *ITSMHandler) TestNotifications(w http.ResponseWriter, r *http.Request) {
	user, ok := RequireAuth(w, r)
	if !ok {
		return
	}
	cfg, err := h.itsmLoadConfig(r.Context())
	if err != nil {
		respondInternalError(w, r, err)
		return
	}
	results := map[string]string{}
	summary := "Windshift ITSM test notification — this is a test message from the ITSM module."

	if cfg.NotifyEmailEnabled {
		switch {
		case h.emailSender == nil || !h.emailSender.IsSMTPConfigured():
			results["email"] = "smtp not configured"
		default:
			body := "<p>" + html.EscapeString(summary) + "</p>"
			if err := h.emailSender.SendCustomEmail(user.Email, "Windshift ITSM test notification", body, summary); err != nil {
				results["email"] = "error: " + err.Error()
			} else {
				results["email"] = "sent"
			}
		}
	}
	if cfg.NotifyTeamsEnabled {
		if cfg.NotifyTeamsWebhook == "" {
			results["teams"] = "webhook not configured"
		} else if err := postITSMChannelWebhook(r.Context(), cfg.NotifyTeamsWebhook, summary); err != nil {
			results["teams"] = "error: " + err.Error()
		} else {
			results["teams"] = "sent"
		}
	}
	if cfg.NotifySlackEnabled {
		if cfg.NotifySlackWebhook == "" {
			results["slack"] = "webhook not configured"
		} else if err := postITSMChannelWebhook(r.Context(), cfg.NotifySlackWebhook, summary); err != nil {
			results["slack"] = "error: " + err.Error()
		} else {
			results["slack"] = "sent"
		}
	}
	respondJSONOK(w, map[string]any{"results": results})
}

// itsmTruncateComment clips a comment body for notification summaries.
func itsmTruncateComment(body string) string {
	body = strings.TrimSpace(body)
	const max = 280
	if len(body) > max {
		return body[:max] + "…"
	}
	return body
}
