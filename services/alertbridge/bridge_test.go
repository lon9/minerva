package alertbridge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"google.golang.org/grpc"

	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

const testToken = "s3cret-token"

type fakeSender struct {
	mu   sync.Mutex
	sent []*notificationv1.SendNotificationRequest
	err  error
}

func (f *fakeSender) SendNotification(_ context.Context, in *notificationv1.SendNotificationRequest, _ ...grpc.CallOption) (*notificationv1.SendNotificationResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	f.sent = append(f.sent, in)
	return &notificationv1.SendNotificationResponse{NotificationId: "n"}, nil
}

func post(t *testing.T, h http.Handler, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/alerts", strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func alert(status, name, severity, summary string) string {
	return `{"status":"` + status + `","labels":{"alertname":"` + name + `","severity":"` + severity + `"},"annotations":{"summary":"` + summary + `"}}`
}

func payload(alerts ...string) string {
	return `{"version":"4","status":"firing","alerts":[` + strings.Join(alerts, ",") + `]}`
}

func newHandler(t *testing.T, s Sender) http.Handler {
	t.Helper()
	h, err := NewHandler(s, testToken)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestHandler_sendsOneOperatorEventPerAlertWithMappedSeverity(t *testing.T) {
	// Arrange
	s := &fakeSender{}
	h := newHandler(t, s)
	body := payload(
		alert("firing", "EtcdSnapshotStale", "critical", "no snapshot"),
		alert("firing", "BackupReplicationStale", "warning", "stale"),
		alert("firing", "Other", "info", "fyi"),
	)

	// Act
	rec := post(t, h, testToken, body)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if len(s.sent) != 3 {
		t.Fatalf("sent %d events, want 3 (one per alert)", len(s.sent))
	}
	want := []notificationv1.Severity{notificationv1.Severity_SEVERITY_ERROR, notificationv1.Severity_SEVERITY_WARNING, notificationv1.Severity_SEVERITY_INFO}
	for i, w := range want {
		if s.sent[i].GetSeverity() != w {
			t.Errorf("alert %d severity = %v, want %v", i, s.sent[i].GetSeverity(), w)
		}
		if s.sent[i].GetScope() != notificationv1.Scope_SCOPE_OPERATOR {
			t.Errorf("alert %d scope = %v, want OPERATOR", i, s.sent[i].GetScope())
		}
	}
	if got := s.sent[0].GetMessage(); got != "[CRITICAL] EtcdSnapshotStale: no snapshot" {
		t.Errorf("message = %q", got)
	}
}

func TestHandler_resolvedAlertIsInfoAndMarked(t *testing.T) {
	s := &fakeSender{}
	rec := post(t, newHandler(t, s), testToken, payload(alert("resolved", "EtcdSnapshotStale", "critical", "no snapshot")))

	if rec.Code != http.StatusOK || len(s.sent) != 1 {
		t.Fatalf("status=%d sent=%d", rec.Code, len(s.sent))
	}
	if s.sent[0].GetSeverity() != notificationv1.Severity_SEVERITY_INFO {
		t.Errorf("severity = %v, want INFO", s.sent[0].GetSeverity())
	}
	if got := s.sent[0].GetMessage(); !strings.HasPrefix(got, "[RESOLVED] EtcdSnapshotStale") {
		t.Errorf("message = %q, want a [RESOLVED] prefix", got)
	}
}

func TestHandler_truncatesLongMessageOnARuneBoundary(t *testing.T) {
	s := &fakeSender{}
	long := strings.Repeat("あ", 100) // 300 bytes
	post(t, newHandler(t, s), testToken, payload(alert("firing", "A", "critical", long)))

	if len(s.sent) != 1 {
		t.Fatalf("sent %d", len(s.sent))
	}
	msg := s.sent[0].GetMessage()
	if len(msg) > MaxMessageBytes {
		t.Fatalf("message is %d bytes, over the %d-byte display limit", len(msg), MaxMessageBytes)
	}
	if !strings.HasSuffix(msg, "…") {
		t.Errorf("message %q should end with an ellipsis", msg)
	}
	if strings.ContainsRune(msg, '�') {
		t.Errorf("message %q was cut inside a rune", msg)
	}
}

func TestHandler_fallsBackWhenNoSummary(t *testing.T) {
	s := &fakeSender{}
	post(t, newHandler(t, s), testToken, payload(`{"status":"firing","labels":{"alertname":"X","severity":"warning"}}`))

	if got := s.sent[0].GetMessage(); got != "[WARNING] X" {
		t.Errorf("message = %q, want %q", got, "[WARNING] X")
	}
}

func TestHandler_collapsesAnExcessOfAlertsIntoOneSummaryEvent(t *testing.T) {
	s := &fakeSender{}
	var alerts []string
	for i := 0; i < MaxAlertsPerRequest+5; i++ {
		alerts = append(alerts, alert("firing", "A", "warning", fmt.Sprintf("s%d", i)))
	}
	rec := post(t, newHandler(t, s), testToken, payload(alerts...))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if len(s.sent) != MaxAlertsPerRequest+1 {
		t.Fatalf("sent %d, want %d (cap plus one summary)", len(s.sent), MaxAlertsPerRequest+1)
	}
	if got := s.sent[len(s.sent)-1].GetMessage(); !strings.Contains(got, "5 more") {
		t.Errorf("summary message = %q", got)
	}
}

func TestHandler_rejectsMissingOrWrongToken(t *testing.T) {
	for name, token := range map[string]string{"missing": "", "wrong": "nope"} {
		t.Run(name, func(t *testing.T) {
			s := &fakeSender{}
			rec := post(t, newHandler(t, s), token, payload(alert("firing", "A", "critical", "s")))

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
			if len(s.sent) != 0 {
				t.Fatal("an unauthenticated request must not send anything")
			}
		})
	}
}

func TestHandler_failsWithA5xxWhenTheNotificationCallFails(t *testing.T) {
	s := &fakeSender{err: errors.New("unavailable")}
	rec := post(t, newHandler(t, s), testToken, payload(alert("firing", "A", "critical", "s")))

	if rec.Code < 500 {
		t.Fatalf("status = %d, want 5xx so Alertmanager retries", rec.Code)
	}
}

func TestHandler_rejectsBadRequests(t *testing.T) {
	h := newHandler(t, &fakeSender{})
	if rec := post(t, h, testToken, "not json"); rec.Code != http.StatusBadRequest {
		t.Errorf("bad json status = %d, want 400", rec.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/alerts", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET status = %d, want 405", rec.Code)
	}
}

func TestNewHandler_requiresTokenAndSender(t *testing.T) {
	if _, err := NewHandler(&fakeSender{}, ""); err == nil {
		t.Error("empty token must be refused: it would accept every request")
	}
	if _, err := NewHandler(nil, testToken); err == nil {
		t.Error("nil sender must be refused")
	}
}

// The message carries no instance, so the targets of a stopped node would be the same line many times.
func TestHandler_alertsThatReadTheSameAreOneEventWithACount(t *testing.T) {
	// Arrange
	s := &fakeSender{}
	var alerts []string
	for range 37 {
		alerts = append(alerts, alert("firing", "ScrapeTargetDown", "warning", "A scrape target is down"))
	}
	alerts = append(alerts, alert("resolved", "ScrapeTargetDown", "warning", "A scrape target is down"))

	// Act
	rec := post(t, newHandler(t, s), testToken, payload(alerts...))

	// Assert
	if rec.Code != http.StatusOK || len(s.sent) != 2 {
		t.Fatalf("status=%d sent=%d, want 200 and 2 (firing, resolved)", rec.Code, len(s.sent))
	}
	if got := s.sent[0].GetMessage(); got != "[WARNING] ScrapeTargetDown: A scrape target is down (x37)" {
		t.Errorf("message = %q", got)
	}
	if got := s.sent[1].GetMessage(); got != "[RESOLVED] ScrapeTargetDown: A scrape target is down" {
		t.Errorf("message = %q", got)
	}
}

func TestHandler_theCountSurvivesALongMessage(t *testing.T) {
	// Arrange
	s := &fakeSender{}
	long := alert("firing", "Long", "critical", strings.Repeat("a", 300))

	// Act
	post(t, newHandler(t, s), testToken, payload(long, long))

	// Assert
	if len(s.sent) != 1 {
		t.Fatalf("sent %d events, want 1", len(s.sent))
	}
	got := s.sent[0].GetMessage()
	if len(got) > MaxMessageBytes || !strings.HasSuffix(got, " (x2)") {
		t.Errorf("message = %q (%d bytes)", got, len(got))
	}
}
