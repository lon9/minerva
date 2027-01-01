package notification

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/db/notificationrepo"
	"github.com/lon9/minerva/pkg/secretbox"
)

type fakeDeliveryQueue struct {
	due []notificationrepo.DueDelivery

	delivered []string
	retried   map[string]time.Time
	failed    map[string]string
	// disableOnFail makes MarkFailed report the destination as newly disabled.
	disableOnFail bool
	claimErr      error
}

func (q *fakeDeliveryQueue) ClaimDue(context.Context, time.Time, int, time.Duration, time.Duration) ([]notificationrepo.DueDelivery, error) {
	if q.claimErr != nil {
		return nil, q.claimErr
	}
	due := q.due
	q.due = nil
	return due, nil
}

func (q *fakeDeliveryQueue) MarkDelivered(_ context.Context, eventID, _ string, _ int) error {
	q.delivered = append(q.delivered, eventID)
	return nil
}

func (q *fakeDeliveryQueue) MarkRetry(_ context.Context, eventID, _ string, _ int, _ string, next time.Time) error {
	if q.retried == nil {
		q.retried = map[string]time.Time{}
	}
	q.retried[eventID] = next
	return nil
}

func (q *fakeDeliveryQueue) MarkFailed(_ context.Context, eventID, _ string, _ int, reason string, _ int, _ string) (bool, error) {
	if q.failed == nil {
		q.failed = map[string]string{}
	}
	q.failed[eventID] = reason
	return q.disableOnFail, nil
}

func (q *fakeDeliveryQueue) FailForDisabledDestinations(context.Context) (int64, error) {
	return 0, nil
}
func (q *fakeDeliveryQueue) DeleteOlderThan(context.Context, time.Time) (int64, error) {
	return 0, nil
}

type fakeDisabledNotifier struct {
	told []notificationrepo.Destination
}

func (n *fakeDisabledNotifier) DestinationDisabled(_ context.Context, d notificationrepo.Destination) {
	n.told = append(n.told, d)
}

type scriptedSender struct {
	result SendResult
	sent   []string
	url    string
}

func (s *scriptedSender) Send(_ context.Context, _, url, text string) SendResult {
	s.url = url
	s.sent = append(s.sent, text)
	return s.result
}

type fixedKeys struct{ openErr error }

func (k fixedKeys) Seal(p, _ []byte) (secretbox.Sealed, error) {
	return secretbox.Sealed{Ciphertext: p}, nil
}
func (k fixedKeys) Open(s secretbox.Sealed, _ []byte) ([]byte, error) {
	if k.openErr != nil {
		return nil, k.openErr
	}
	return s.Ciphertext, nil
}

var workerNow = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

func dueDelivery(eventID string, attempts int) notificationrepo.DueDelivery {
	return notificationrepo.DueDelivery{
		EventID: eventID, Attempts: attempts, EventType: "build.failed", Severity: "ERROR",
		Payload: `{"title":"Build failed","message":"step 3 exited 1"}`,
		Destination: notificationrepo.Destination{
			ID: "d1", Channel: "SLACK", Name: "ops", CreatedBy: "user-1",
			Sealed: secretbox.Sealed{Ciphertext: []byte("https://hooks.slack.com/services/T/B/X")},
		},
	}
}

func newTestDeliveryWorker(q *fakeDeliveryQueue, s *scriptedSender, keys SecretKeys, n *fakeDisabledNotifier) *DeliveryWorker {
	w := NewDeliveryWorker(q, keys, s, n, DeliveryWorkerConfig{}, nil)
	w.now = func() time.Time { return workerNow }
	return w
}

func TestDeliveryWorker_RunOnce(t *testing.T) {
	tests := []struct {
		name          string
		attempts      int
		result        SendResult
		openErr       error
		disableOnFail bool
		wantDelivered bool
		wantRetryIn   time.Duration // 0 = not retried
		wantFailed    bool
		wantTold      bool
	}{
		{name: "a 2xx closes the delivery", result: SendResult{HTTPStatus: 204, Delivered: true}, wantDelivered: true},
		{name: "a 5xx is retried after the first backoff", result: SendResult{HTTPStatus: 502, Error: "HTTP 502"}, wantRetryIn: 30 * time.Second},
		{name: "the backoff doubles with each attempt", attempts: 2, result: SendResult{HTTPStatus: 500, Error: "HTTP 500"}, wantRetryIn: 2 * time.Minute},
		{name: "a network error is retried", result: SendResult{Error: "could not reach the destination"}, wantRetryIn: 30 * time.Second},
		{name: "a 429 waits the Retry-After", result: SendResult{HTTPStatus: 429, Error: "HTTP 429", RetryAfter: 7 * time.Second}, wantRetryIn: 7 * time.Second},
		{name: "a 429 without Retry-After uses the backoff", result: SendResult{HTTPStatus: 429, Error: "HTTP 429"}, wantRetryIn: 30 * time.Second},
		{name: "a revoked webhook (404) fails at once", result: SendResult{HTTPStatus: 404, Error: "HTTP 404"}, wantFailed: true},
		{name: "the last attempt fails the delivery", attempts: 7, result: SendResult{HTTPStatus: 500, Error: "HTTP 500"}, wantFailed: true},
		{name: "an unopenable stored url fails at once", openErr: errors.New("key rotated"), wantFailed: true},
		{name: "the owner is told when the destination gets disabled", result: SendResult{HTTPStatus: 404, Error: "HTTP 404"}, disableOnFail: true, wantFailed: true, wantTold: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			q := &fakeDeliveryQueue{due: []notificationrepo.DueDelivery{dueDelivery("e1", tc.attempts)}, disableOnFail: tc.disableOnFail}
			s := &scriptedSender{result: tc.result}
			n := &fakeDisabledNotifier{}
			w := newTestDeliveryWorker(q, s, fixedKeys{openErr: tc.openErr}, n)

			// Act
			claimed, err := w.RunOnce(context.Background())

			// Assert
			if err != nil || claimed != 1 {
				t.Fatalf("RunOnce = %d, %v", claimed, err)
			}
			if got := len(q.delivered) == 1; got != tc.wantDelivered {
				t.Errorf("delivered = %v, want %v", got, tc.wantDelivered)
			}
			next, retried := q.retried["e1"]
			if retried != (tc.wantRetryIn > 0) || (retried && next.Sub(workerNow) != tc.wantRetryIn) {
				t.Errorf("retry = %v at +%v, want +%v", retried, next.Sub(workerNow), tc.wantRetryIn)
			}
			if _, failed := q.failed["e1"]; failed != tc.wantFailed {
				t.Errorf("failed = %v, want %v", failed, tc.wantFailed)
			}
			if told := len(n.told) == 1; told != tc.wantTold {
				t.Errorf("owner told = %v, want %v", told, tc.wantTold)
			}
		})
	}
}

func TestDeliveryWorker_SendsTheOpenedURLAndABodyBuiltFromTheEvent(t *testing.T) {
	// Arrange
	q := &fakeDeliveryQueue{due: []notificationrepo.DueDelivery{dueDelivery("e1", 0)}}
	s := &scriptedSender{result: SendResult{HTTPStatus: 200, Delivered: true}}
	w := newTestDeliveryWorker(q, s, fixedKeys{}, &fakeDisabledNotifier{})

	// Act
	_, _ = w.RunOnce(context.Background())

	// Assert
	if s.url != "https://hooks.slack.com/services/T/B/X" {
		t.Errorf("sent to %q, want the opened webhook url", s.url)
	}
	text := s.sent[0]
	for _, want := range []string{"build.failed", "Build failed", "step 3 exited 1"} {
		if !strings.Contains(text, want) {
			t.Errorf("text %q lacks %q", text, want)
		}
	}
}

func TestDeliveryWorker_FailureReasonsNeverContainTheWebhookURL(t *testing.T) {
	// Arrange
	q := &fakeDeliveryQueue{due: []notificationrepo.DueDelivery{dueDelivery("e1", 0)}}
	w := newTestDeliveryWorker(q, &scriptedSender{}, fixedKeys{openErr: errors.New("open https://hooks.slack.com/services/T/B/X failed")}, &fakeDisabledNotifier{})

	// Act
	_, _ = w.RunOnce(context.Background())

	// Assert
	if reason := q.failed["e1"]; strings.Contains(reason, "hooks.slack.com") {
		t.Fatalf("stored reason %q leaks the url", reason)
	}
}

func TestDeliveryWorker_ClaimErrorIsReturned(t *testing.T) {
	q := &fakeDeliveryQueue{claimErr: errors.New("db down")}
	w := newTestDeliveryWorker(q, &scriptedSender{}, fixedKeys{}, &fakeDisabledNotifier{})

	if _, err := w.RunOnce(context.Background()); err == nil {
		t.Fatal("RunOnce swallowed the claim error")
	}
}

func TestDeliveryText(t *testing.T) {
	tests := []struct {
		name, eventType, severity, payload string
		want                               []string
	}{
		{"title and message", "x.y", "WARNING", `{"title":"T","message":"M"}`, []string{"x.y", "WARNING", "T", "M"}},
		{"no payload text falls back to the event type", "x.y", "INFO", `{}`, []string{"x.y"}},
		{"a payload that is not json is ignored", "x.y", "INFO", `not json`, []string{"x.y"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := deliveryText(tc.eventType, tc.severity, tc.payload)
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("deliveryText = %q, lacks %q", got, w)
				}
			}
		})
	}
}
