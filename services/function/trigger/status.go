package trigger

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// Messages recorded with a non-Running state. They are fixed strings, not the
// underlying error, because they are shown to the Function's owner.
const (
	messageSubscriptionNotFound = "no active topic and subscription with that name exists in the project; the trigger starts once it does"
	messageServeFailed          = "the dispatcher could not serve this trigger and is retrying"
)

// Status is what the dispatcher reports about one trigger.
type Status struct {
	State   paasv1beta1.FunctionTriggerState
	Message string
}

// Reporter receives what the dispatcher learns about each trigger. Calls come
// from the trigger's own goroutine and must not block for long.
type Reporter interface {
	// Report records the trigger's current state.
	Report(ctx context.Context, key Key, status Status)
	// Dropped records that a message ran out of deliveries (the Subscription's
	// max_deliver) and will not be delivered again.
	Dropped(ctx context.Context, key Key)
}

type nopReporter struct{}

func (nopReporter) Report(context.Context, Key, Status) {}
func (nopReporter) Dropped(context.Context, Key)        {}

// statusForFailure maps why a trigger stopped to what its owner can act on.
func statusForFailure(err error) Status {
	if errors.Is(err, ErrSubscriptionNotFound) || errors.Is(err, ErrConsumerGone) {
		return Status{State: paasv1beta1.FunctionTriggerSubscriptionNotFound, Message: messageSubscriptionNotFound}
	}
	return Status{State: paasv1beta1.FunctionTriggerError, Message: messageServeFailed}
}

// StatusWriter is a Reporter that writes Function.status.triggers. It skips a
// report identical to the last one written, so a trigger retrying every few
// seconds does not write every few seconds.
type StatusWriter struct {
	client client.Client
	now    func() time.Time
	logger *slog.Logger

	mu   sync.Mutex
	last map[Key]Status
}

// NewStatusWriter returns a StatusWriter; now supplies transition times.
func NewStatusWriter(c client.Client, now func() time.Time) *StatusWriter {
	return &StatusWriter{client: c, now: now, logger: slog.Default(), last: map[Key]Status{}}
}

var _ Reporter = (*StatusWriter)(nil)

func (w *StatusWriter) Report(ctx context.Context, key Key, status Status) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if prev, ok := w.last[key]; ok && prev == status {
		return
	}
	if w.update(ctx, key, func(t *paasv1beta1.FunctionTriggerStatus, isNew bool) {
		if isNew || t.State != status.State {
			t.LastTransitionTime = metav1.NewTime(w.now())
		}
		t.State, t.Message = status.State, status.Message
	}) {
		w.last[key] = status
	}
}

func (w *StatusWriter) Dropped(ctx context.Context, key Key) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.update(ctx, key, func(t *paasv1beta1.FunctionTriggerStatus, isNew bool) {
		if isNew {
			// A drop implies the trigger was running; it has no other state yet.
			t.State, t.LastTransitionTime = paasv1beta1.FunctionTriggerRunning, metav1.NewTime(w.now())
		}
		dropped := metav1.NewTime(w.now())
		t.LastDroppedTime = &dropped
	})
}

// update applies change to the trigger's entry under an optimistic lock (the
// orchestrator writes the rest of the status) and reports whether it was
// written. A Function that no longer exists is not an error.
func (w *StatusWriter) update(ctx context.Context, key Key, change func(t *paasv1beta1.FunctionTriggerStatus, isNew bool)) bool {
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var fn paasv1beta1.Function
		if err := w.client.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: key.Function}, &fn); err != nil {
			return err
		}
		orig := fn.DeepCopy()
		index := -1
		for i := range fn.Status.Triggers {
			if fn.Status.Triggers[i].Name == key.Trigger {
				index = i
			}
		}
		isNew := index < 0
		if isNew {
			fn.Status.Triggers = append(fn.Status.Triggers, paasv1beta1.FunctionTriggerStatus{Name: key.Trigger})
			index = len(fn.Status.Triggers) - 1
		}
		change(&fn.Status.Triggers[index], isNew)
		return w.client.Status().Patch(ctx, &fn, client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{}))
	})
	switch {
	case err == nil:
		return true
	case apierrors.IsNotFound(err):
		return false
	default:
		w.logger.Warn("function-trigger: writing trigger status failed", "trigger", key.String(), "error", err)
		return false
	}
}
