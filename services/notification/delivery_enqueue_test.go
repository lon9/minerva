package notification

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/safehttp"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

type fakeEnqueuer struct {
	err    error
	events []string
}

func (f *fakeEnqueuer) EnqueueForEvent(_ context.Context, eventID string, _ time.Time) (int64, error) {
	f.events = append(f.events, eventID)
	return 1, f.err
}

type innerFanOutStub struct {
	err   error
	calls int
}

func (f *innerFanOutStub) FanOut(context.Context, string, *notificationv1.NotificationEvent, string) error {
	f.calls++
	return f.err
}

func TestDeliveryFanOut_QueuesDestinationDeliveriesBesideTheRecipientFanOut(t *testing.T) {
	tests := []struct {
		name        string
		scope       notificationv1.Scope
		wantQueued  bool
		wantInner   int
		withoutNext bool
	}{
		{name: "project events are queued and fanned out", scope: notificationv1.Scope_SCOPE_PROJECT, wantQueued: true, wantInner: 1},
		{name: "operator events are queued and fanned out", scope: notificationv1.Scope_SCOPE_OPERATOR, wantQueued: true, wantInner: 1},
		{name: "principal events never go to a destination", scope: notificationv1.Scope_SCOPE_PRINCIPAL, wantInner: 1},
		{name: "destinations work without a recipient fan-out", scope: notificationv1.Scope_SCOPE_PROJECT, wantQueued: true, withoutNext: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			enq, inner := &fakeEnqueuer{}, &innerFanOutStub{}
			var next RecipientFanOut = inner
			if tc.withoutNext {
				next = nil
			}
			f := NewDeliveryFanOut(next, enq)

			// Act
			err := f.FanOut(context.Background(), "e1", &notificationv1.NotificationEvent{Scope: tc.scope}, "build")

			// Assert
			if err != nil {
				t.Fatalf("FanOut: %v", err)
			}
			if queued := len(enq.events) == 1; queued != tc.wantQueued {
				t.Errorf("queued = %v, want %v", queued, tc.wantQueued)
			}
			if inner.calls != tc.wantInner {
				t.Errorf("inner calls = %d, want %d", inner.calls, tc.wantInner)
			}
		})
	}
}

func TestDeliveryFanOut_AnEnqueueErrorFailsSoTheEventIsRetried(t *testing.T) {
	// Arrange
	f := NewDeliveryFanOut(&innerFanOutStub{}, &fakeEnqueuer{err: errors.New("db down")})

	// Act
	err := f.FanOut(context.Background(), "e1", &notificationv1.NotificationEvent{Scope: notificationv1.Scope_SCOPE_PROJECT}, "build")

	// Assert
	if err == nil {
		t.Fatal("FanOut swallowed the enqueue error; the event would be marked done without its deliveries")
	}
}

func TestDeliveryFanOut_DestinationsStillQueueWhenRecipientResolutionFails(t *testing.T) {
	// Arrange: IAM is down, so the recipient fan-out fails.
	enq := &fakeEnqueuer{}
	f := NewDeliveryFanOut(&innerFanOutStub{err: errors.New("iam down")}, enq)

	// Act
	err := f.FanOut(context.Background(), "e1", &notificationv1.NotificationEvent{Scope: notificationv1.Scope_SCOPE_OPERATOR}, "alerts")

	// Assert
	if err == nil {
		t.Fatal("the recipient error must still fail the fan-out so the event is retried")
	}
	if len(enq.events) != 1 {
		t.Fatalf("queued = %v, want the destination delivery queued despite the IAM failure", enq.events)
	}
}

func TestHTTPWebhookSender_ReadsRetryAfterOnA429(t *testing.T) {
	tests := []struct {
		name   string
		header string
		want   time.Duration
	}{
		{"whole seconds", "7", 7 * time.Second},
		{"fractional seconds (Discord)", "1.5", 1500 * time.Millisecond},
		{"missing", "", 0},
		{"an http date is not understood", "Wed, 21 Oct 2026 07:28:00 GMT", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.header != "" {
					w.Header().Set("Retry-After", tc.header)
				}
				w.WriteHeader(http.StatusTooManyRequests)
			}))
			defer srv.Close()
			sender := NewHTTPWebhookSender(safehttp.New(safehttp.Options{AllowInsecure: true, SameHostRedirectsOnly: true}))

			// Act
			res := sender.Send(context.Background(), channelSlack, srv.URL, "hi")

			// Assert
			if res.Delivered || res.HTTPStatus != http.StatusTooManyRequests || res.RetryAfter != tc.want {
				t.Fatalf("result = %+v, want a 429 with RetryAfter %v", res, tc.want)
			}
		})
	}
}
