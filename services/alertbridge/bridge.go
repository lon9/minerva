// Package alertbridge turns Alertmanager webhook calls into Operator-scope
// notifications (OPS-04, ADR-0135 Decision 10). It is a second path on top of
// Alertmanager's direct Discord/Slack receiver, never a replacement: the
// direct path keeps working when the notification service, Postgres or this
// bridge is down.
//
// The bridge calls NotificationPlatformAdminService.SendNotification as a
// platform-automation service account (ADR-0125). The event carries only the
// message (it becomes event_type, so destinations show that one line) and a
// severity; scope=OPERATOR reaches the Operator bell and every PLATFORM
// destination whose min_severity and prefixes match.
package alertbridge

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"google.golang.org/grpc"

	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

const (
	// MaxMessageBytes is the notification display limit for event_type
	// (services/notification maxEventTypeLength).
	MaxMessageBytes = 128
	// MaxAlertsPerRequest caps events per webhook call. Alertmanager groups by
	// alertname (and mostly job), so a normal call is a handful; a storm beyond this is
	// collapsed into one summary event instead of flooding the bell.
	MaxAlertsPerRequest = 20
	maxBodyBytes        = 1 << 20
	ellipsis            = "…"
)

// Sender is the slice of the generated NotificationPlatformAdminService client the bridge uses.
type Sender interface {
	SendNotification(ctx context.Context, in *notificationv1.SendNotificationRequest, opts ...grpc.CallOption) (*notificationv1.SendNotificationResponse, error)
}

type webhookPayload struct {
	Alerts []webhookAlert `json:"alerts"`
}

type webhookAlert struct {
	Status      string            `json:"status"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
}

// Handler serves the Alertmanager webhook.
type Handler struct {
	sender Sender
	token  []byte
	logger *slog.Logger
}

// NewHandler builds the handler. An empty token is refused: it would accept every request.
func NewHandler(sender Sender, token string) (*Handler, error) {
	if sender == nil {
		return nil, errors.New("alertbridge: a Sender is required")
	}
	if token == "" {
		return nil, errors.New("alertbridge: a bearer token is required")
	}
	return &Handler{sender: sender, token: []byte(token), logger: slog.Default()}, nil
}

func (h *Handler) authorized(r *http.Request) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && subtle.ConstantTimeCompare([]byte(got), h.token) == 1
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var p webhookPayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&p); err != nil {
		http.Error(w, "invalid alertmanager payload", http.StatusBadRequest)
		return
	}

	requests := buildRequests(p.Alerts)
	failed := 0
	for _, req := range requests {
		if _, err := h.sender.SendNotification(r.Context(), req); err != nil {
			failed++
			h.logger.ErrorContext(r.Context(), "alertbridge: send notification failed", "error", err)
		}
	}
	if failed > 0 {
		// 5xx makes Alertmanager retry the whole group; a retry may repeat the
		// events that did go through, which is the safe direction for an alert.
		http.Error(w, fmt.Sprintf("%d of %d notifications failed", failed, len(requests)), http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// buildRequests makes one event per message. Alerts whose messages are identical (the targets of one
// stopped node differ only in labels the message does not show) become one event with a count.
func buildRequests(alerts []webhookAlert) []*notificationv1.SendNotificationRequest {
	counts := make(map[eventText]int, len(alerts))
	var events []eventText
	for _, a := range alerts {
		e := eventFor(a)
		if counts[e] == 0 {
			events = append(events, e)
		}
		counts[e]++
	}

	shown := events
	if len(shown) > MaxAlertsPerRequest {
		shown = shown[:MaxAlertsPerRequest]
	}
	out := make([]*notificationv1.SendNotificationRequest, 0, len(shown)+1)
	for _, e := range shown {
		suffix := ""
		if n := counts[e]; n > 1 {
			suffix = fmt.Sprintf(" (x%d)", n)
		}
		out = append(out, operatorEvent(e.severity, e.message, suffix))
	}
	extra := 0
	for _, e := range events[len(shown):] {
		extra += counts[e]
	}
	if extra > 0 {
		out = append(out, operatorEvent(notificationv1.Severity_SEVERITY_WARNING, fmt.Sprintf("[ALERTS] %d more alerts not listed", extra), ""))
	}
	return out
}

func operatorEvent(severity notificationv1.Severity, message, suffix string) *notificationv1.SendNotificationRequest {
	return &notificationv1.SendNotificationRequest{
		Scope:    notificationv1.Scope_SCOPE_OPERATOR,
		Severity: severity,
		Message:  truncate(message, MaxMessageBytes-len(suffix)) + suffix,
	}
}

// eventText is what an Operator sees of an alert.
type eventText struct {
	severity notificationv1.Severity
	message  string
}

func eventFor(a webhookAlert) eventText {
	resolved := a.Status == "resolved"
	severity := notificationv1.Severity_SEVERITY_INFO
	label := "INFO"
	if resolved {
		label = "RESOLVED"
	} else {
		switch a.Labels["severity"] {
		case "critical":
			severity, label = notificationv1.Severity_SEVERITY_ERROR, "CRITICAL"
		case "warning":
			severity, label = notificationv1.Severity_SEVERITY_WARNING, "WARNING"
		}
	}
	name := a.Labels["alertname"]
	if name == "" {
		name = "alert"
	}
	msg := fmt.Sprintf("[%s] %s", label, name)
	if summary := a.Annotations["summary"]; summary != "" {
		msg += ": " + summary
	}
	return eventText{severity: severity, message: msg}
}

// truncate cuts s to limit bytes on a rune boundary, ending in an ellipsis when it cut.
func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit - len(ellipsis)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + ellipsis
}
