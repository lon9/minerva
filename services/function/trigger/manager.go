package trigger

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Key identifies one trigger of one Function.
type Key struct {
	Namespace string
	Function  string
	Trigger   string
}

func (k Key) String() string { return k.Namespace + "/" + k.Function + "/" + k.Trigger }

// Spec is one trigger the dispatcher must serve. Two Specs with the same Key
// but different fields mean the trigger changed and must be restarted.
type Spec struct {
	Key          Key
	ProjectID    string
	Topic        string
	Subscription string
	Path         string
	BatchSize    int
}

// StartFunc serves one trigger until ctx is cancelled (returning nil), the
// Consumer is gone (ErrConsumerGone) or something fails (any other error);
// the Manager retries both, re-resolving the Subscription each time.
type StartFunc func(ctx context.Context, spec Spec) error

// Manager keeps exactly one running StartFunc per desired Spec.
type Manager struct {
	start      StartFunc
	retryDelay time.Duration
	logger     *slog.Logger
	// Reporter, when set before the first Sync, is told why a trigger failed.
	Reporter Reporter

	mu      sync.Mutex
	running map[Key]*running
	wg      sync.WaitGroup
	stopped bool
}

type running struct {
	spec   Spec
	cancel context.CancelFunc
}

// NewManager returns a Manager whose failed triggers are retried after retryDelay.
func NewManager(start StartFunc, retryDelay time.Duration) *Manager {
	return &Manager{start: start, retryDelay: retryDelay, logger: slog.Default(), running: map[Key]*running{}}
}

// Sync makes the running set equal to desired: it starts new triggers, stops
// removed ones and restarts changed ones. It never blocks on a trigger.
func (m *Manager) Sync(desired []Spec) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		return
	}
	want := make(map[Key]Spec, len(desired))
	for _, s := range desired {
		want[s.Key] = s
	}
	for key, r := range m.running {
		if s, ok := want[key]; !ok || s != r.spec {
			r.cancel()
			delete(m.running, key)
		}
	}
	for key, s := range want {
		if _, ok := m.running[key]; ok {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		m.running[key] = &running{spec: s, cancel: cancel}
		m.wg.Add(1)
		go m.supervise(ctx, s)
	}
}

// Stop cancels every trigger and waits for them to return.
func (m *Manager) Stop() {
	m.mu.Lock()
	m.stopped = true
	for key, r := range m.running {
		r.cancel()
		delete(m.running, key)
	}
	m.mu.Unlock()
	m.wg.Wait()
}

// supervise reruns the trigger after failures. A trigger whose Consumer is gone
// is retried too: the start function re-resolves the Subscription by name, so a
// Subscription deleted and recreated under the same name is picked up again.
func (m *Manager) supervise(ctx context.Context, s Spec) {
	defer m.wg.Done()
	for ctx.Err() == nil {
		err := m.start(ctx, s)
		switch {
		case err == nil || ctx.Err() != nil:
			return
		default:
			m.logger.Warn("function-trigger: trigger failed, retrying", "trigger", s.Key.String(), "error", err)
			m.reporter().Report(ctx, s.Key, statusForFailure(err))
			if !sleep(ctx, m.retryDelay) {
				return
			}
		}
	}
}

func (m *Manager) reporter() Reporter {
	if m.Reporter == nil {
		return nopReporter{}
	}
	return m.Reporter
}
