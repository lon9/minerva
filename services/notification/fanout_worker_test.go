package notification

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/db/notificationrepo"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// fakeFanOutQueue stands in for *notificationrepo.EventRepository's
// ClaimFanOut/MarkFanOutDone. Each ClaimFanOut call returns the next prepared
// batch (an empty one once they run out).
type fakeFanOutQueue struct {
	mu         sync.Mutex
	batches    [][]notificationrepo.Event
	claimErr   error
	done       []string
	failed     map[string]string
	markErr    error
	claimCalls int
	limits     []int
}

func (q *fakeFanOutQueue) ClaimFanOut(_ context.Context, limit int, _ time.Duration) ([]notificationrepo.Event, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.claimCalls++
	q.limits = append(q.limits, limit)
	if q.claimErr != nil {
		return nil, q.claimErr
	}
	if len(q.batches) == 0 {
		return nil, nil
	}
	batch := q.batches[0]
	q.batches = q.batches[1:]
	return batch, nil
}

func (q *fakeFanOutQueue) MarkFanOutDone(_ context.Context, eventID string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.done = append(q.done, eventID)
	return nil
}

func (q *fakeFanOutQueue) MarkFanOutFailed(_ context.Context, eventID, reason string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.failed == nil {
		q.failed = map[string]string{}
	}
	q.failed[eventID] = reason
	return q.markErr
}

func (q *fakeFanOutQueue) doneIDs() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]string(nil), q.done...)
}

// recordingFanOut records what the worker handed FanOut, and fails for the
// event IDs in failFor.
type recordingFanOut struct {
	failFor map[string]error

	mu     sync.Mutex
	events map[string]*notificationv1.NotificationEvent
	source map[string]string
}

func (f *recordingFanOut) FanOut(_ context.Context, eventID string, e *notificationv1.NotificationEvent, sourceService string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.events == nil {
		f.events, f.source = map[string]*notificationv1.NotificationEvent{}, map[string]string{}
	}
	f.events[eventID], f.source[eventID] = e, sourceService
	return f.failFor[eventID]
}

func (f *recordingFanOut) handled() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.events)
}

func queuedEvent(id, scope, projectID string) notificationrepo.Event {
	e := notificationrepo.Event{ID: id, EventType: "build.succeeded", SourceService: "build", Scope: scope, FanOutPending: true}
	if projectID != "" {
		e.ProjectID = &projectID
	}
	return e
}

func testFanOutWorkerConfig() FanOutWorkerConfig {
	return FanOutWorkerConfig{BatchSize: 10, Lease: time.Minute, Interval: 5 * time.Millisecond, Concurrency: 2}
}

func TestFanOutWorkerRunOnceFansOutEachClaimedEventAndMarksItDone(t *testing.T) {
	// Arrange
	queue := &fakeFanOutQueue{batches: [][]notificationrepo.Event{{
		queuedEvent("e1", "PROJECT", "proj-1"),
		queuedEvent("e2", "OPERATOR", ""),
	}}}
	fanOut := &recordingFanOut{}
	worker := NewFanOutWorker(queue, fanOut, testFanOutWorkerConfig(), nil)

	// Act
	claimed, err := worker.RunOnce(context.Background())

	// Assert
	if err != nil || claimed != 2 {
		t.Fatalf("RunOnce = %d, %v, want 2, nil", claimed, err)
	}
	if got := queue.doneIDs(); len(got) != 2 {
		t.Fatalf("marked done %v, want both events", got)
	}
	e1 := fanOut.events["e1"]
	if e1.GetScope() != notificationv1.Scope_SCOPE_PROJECT || e1.GetProjectId() != "proj-1" || fanOut.source["e1"] != "build" {
		t.Fatalf("FanOut got %+v from %q, want a PROJECT event of proj-1 from build", e1, fanOut.source["e1"])
	}
	if fanOut.events["e2"].GetScope() != notificationv1.Scope_SCOPE_OPERATOR {
		t.Fatalf("FanOut got %+v, want an OPERATOR event", fanOut.events["e2"])
	}
}

func TestFanOutWorkerLeavesAFailedEventPendingAndStillProcessesTheRest(t *testing.T) {
	// Arrange: IAM is unavailable for e1 only. e1 must stay in the queue (its
	// lease will expire and it is retried); e2 must not be held up by it.
	queue := &fakeFanOutQueue{batches: [][]notificationrepo.Event{{
		queuedEvent("e1", "PROJECT", "proj-1"),
		queuedEvent("e2", "PROJECT", "proj-2"),
	}}}
	fanOut := &recordingFanOut{failFor: map[string]error{"e1": errors.New("iam admin unavailable")}}
	worker := NewFanOutWorker(queue, fanOut, testFanOutWorkerConfig(), nil)

	// Act
	claimed, err := worker.RunOnce(context.Background())

	// Assert
	if err != nil || claimed != 2 {
		t.Fatalf("RunOnce = %d, %v, want 2, nil (a failed event is retried, not an error)", claimed, err)
	}
	if got := queue.doneIDs(); len(got) != 1 || got[0] != "e2" {
		t.Fatalf("marked done %v, want only [e2]", got)
	}
}

func TestFanOutWorkerRunOnceReturnsTheClaimError(t *testing.T) {
	wantErr := errors.New("postgres down")
	worker := NewFanOutWorker(&fakeFanOutQueue{claimErr: wantErr}, &recordingFanOut{}, testFanOutWorkerConfig(), nil)

	_, err := worker.RunOnce(context.Background())

	if !errors.Is(err, wantErr) {
		t.Fatalf("RunOnce error = %v, want wrapping %v", err, wantErr)
	}
}

func TestFanOutWorkerRunOnceClaimsAtMostBatchSizeEvents(t *testing.T) {
	queue := &fakeFanOutQueue{}
	cfg := testFanOutWorkerConfig()
	cfg.BatchSize = 7
	worker := NewFanOutWorker(queue, &recordingFanOut{}, cfg, nil)

	if _, err := worker.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	if len(queue.limits) != 1 || queue.limits[0] != 7 {
		t.Fatalf("claim limits = %v, want [7]", queue.limits)
	}
}

func TestFanOutWorkerRunKeepsDrainingAFullBatchWithoutWaiting(t *testing.T) {
	// Arrange: two full batches back to back, then an empty queue. With an
	// hour-long Interval the second batch is only reached in time if a full
	// batch makes Run claim again immediately.
	cfg := testFanOutWorkerConfig()
	cfg.BatchSize = 2
	cfg.Interval = time.Hour
	queue := &fakeFanOutQueue{batches: [][]notificationrepo.Event{
		{queuedEvent("e1", "PROJECT", "p"), queuedEvent("e2", "PROJECT", "p")},
		{queuedEvent("e3", "PROJECT", "p"), queuedEvent("e4", "PROJECT", "p")},
	}}
	fanOut := &recordingFanOut{}
	worker := NewFanOutWorker(queue, fanOut, cfg, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)

	// Act
	go func() { finished <- worker.Run(ctx) }()

	// Assert
	deadline := time.After(5 * time.Second)
	for fanOut.handled() < 4 {
		select {
		case <-deadline:
			t.Fatalf("handled %d events, want 4 (a full batch must be followed by an immediate claim)", fanOut.handled())
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatalf("Run = %v, want nil after the context was cancelled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after the context was cancelled")
	}
}

func TestFanOutWorkerRunSurvivesAClaimErrorAndPollsAgain(t *testing.T) {
	// A transient Postgres error must not stop the loop for good: the next tick
	// claims again.
	queue := &fakeFanOutQueue{claimErr: errors.New("postgres restarting")}
	worker := NewFanOutWorker(queue, &recordingFanOut{}, testFanOutWorkerConfig(), nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)

	go func() { finished <- worker.Run(ctx) }()

	deadline := time.After(5 * time.Second)
	for {
		queue.mu.Lock()
		calls := queue.claimCalls
		queue.mu.Unlock()
		if calls >= 3 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("claimed %d times, want the loop to keep polling after an error", calls)
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	<-finished
}

// fanOutFailureMetrics records FanOutFailed calls.
type fanOutFailureMetrics struct {
	Metrics
	mu      sync.Mutex
	sources []string
}

func (m *fanOutFailureMetrics) FanOutFailed(_ context.Context, source string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sources = append(m.sources, source)
}

func TestFanOutWorkerGivesUpOnAnEventIAMCallsInvalid(t *testing.T) {
	// Arrange: wrapped the way RecipientResolver and FanOutService wrap it.
	invalid := fmt.Errorf("notification: resolve recipients: %w",
		fmt.Errorf("notification: check permission: %w", status.Error(codes.InvalidArgument, "unknown permission key")))
	queue := &fakeFanOutQueue{batches: [][]notificationrepo.Event{{queuedEvent("e1", "PROJECT", "proj-1")}}}
	metrics := &fanOutFailureMetrics{Metrics: nopMetrics{}}
	cfg := testFanOutWorkerConfig()
	cfg.Metrics = metrics
	worker := NewFanOutWorker(queue, &recordingFanOut{failFor: map[string]error{"e1": invalid}}, cfg, nil)

	// Act
	_, err := worker.RunOnce(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if reason := queue.failed["e1"]; !strings.Contains(reason, "unknown permission key") {
		t.Fatalf("failure reason = %q, want the IAM error", reason)
	}
	if got := queue.doneIDs(); len(got) != 0 {
		t.Fatalf("marked done %v, want none", got)
	}
	if len(metrics.sources) != 1 || metrics.sources[0] != "build" {
		t.Fatalf("FanOutFailed sources = %v, want [build]", metrics.sources)
	}
}

func TestFanOutWorkerKeepsRetryingOtherErrors(t *testing.T) {
	for name, cause := range map[string]error{
		"unavailable":       status.Error(codes.Unavailable, "iam down"),
		"permission denied": status.Error(codes.PermissionDenied, "no role binding yet"),
		"unknown":           status.Error(codes.Unknown, "boom"),
		"not a status":      errors.New("postgres down"),
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			queue := &fakeFanOutQueue{batches: [][]notificationrepo.Event{{queuedEvent("e1", "PROJECT", "proj-1")}}}
			worker := NewFanOutWorker(queue, &recordingFanOut{failFor: map[string]error{"e1": fmt.Errorf("wrapped: %w", cause)}}, testFanOutWorkerConfig(), nil)

			// Act
			_, err := worker.RunOnce(context.Background())

			// Assert
			if err != nil {
				t.Fatalf("RunOnce: %v", err)
			}
			if len(queue.failed) != 0 || len(queue.doneIDs()) != 0 {
				t.Fatalf("failed = %v, done = %v, want the event left pending", queue.failed, queue.doneIDs())
			}
		})
	}
}

func TestFanOutWorkerGivesUpOnRecipientsStillDeniedAfterTheDeadline(t *testing.T) {
	// A deleted Project, or one that never existed, is answered with
	// PermissionDenied for ever.
	denied := status.Error(codes.PermissionDenied, "no role binding")
	for name, tc := range map[string]struct {
		queuedFor time.Duration
		cause     error
		givenUp   bool
	}{
		"denied past the deadline":        {queuedFor: 25 * time.Hour, cause: denied, givenUp: true},
		"denied before the deadline":      {queuedFor: 23 * time.Hour, cause: denied},
		"IAM down past the deadline":      {queuedFor: 25 * time.Hour, cause: status.Error(codes.Unavailable, "iam down")},
		"database down past the deadline": {queuedFor: 25 * time.Hour, cause: errors.New("postgres down")},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := queuedEvent("e1", "PROJECT", "proj-1")
			e.QueuedFor = tc.queuedFor
			queue := &fakeFanOutQueue{batches: [][]notificationrepo.Event{{e}}}
			metrics := &fanOutFailureMetrics{Metrics: nopMetrics{}}
			cfg := testFanOutWorkerConfig()
			cfg.Metrics = metrics
			worker := NewFanOutWorker(queue, &recordingFanOut{failFor: map[string]error{"e1": fmt.Errorf("wrapped: %w", tc.cause)}}, cfg, nil)

			// Act
			_, err := worker.RunOnce(context.Background())

			// Assert
			if err != nil {
				t.Fatalf("RunOnce: %v", err)
			}
			reason, gaveUp := queue.failed["e1"]
			if gaveUp != tc.givenUp || len(queue.doneIDs()) != 0 {
				t.Fatalf("failed = %v, done = %v, want given up = %t", queue.failed, queue.doneIDs(), tc.givenUp)
			}
			if tc.givenUp && (!strings.Contains(reason, "no role binding") || len(metrics.sources) != 1) {
				t.Fatalf("reason = %q, FanOutFailed = %v", reason, metrics.sources)
			}
		})
	}
}

func TestFanOutWorkerDoesNotCountAFailureItCouldNotRecord(t *testing.T) {
	// Arrange: the event stays pending, so it is not yet given up.
	queue := &fakeFanOutQueue{markErr: errors.New("postgres down"), batches: [][]notificationrepo.Event{{queuedEvent("e1", "PROJECT", "proj-1")}}}
	metrics := &fanOutFailureMetrics{Metrics: nopMetrics{}}
	cfg := testFanOutWorkerConfig()
	cfg.Metrics = metrics
	worker := NewFanOutWorker(queue, &recordingFanOut{failFor: map[string]error{"e1": status.Error(codes.InvalidArgument, "bad")}}, cfg, nil)

	// Act
	_, err := worker.RunOnce(context.Background())

	// Assert
	if err != nil || len(metrics.sources) != 0 {
		t.Fatalf("err = %v, FanOutFailed sources = %v, want nil and none", err, metrics.sources)
	}
}
