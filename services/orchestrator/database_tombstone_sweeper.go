package orchestrator

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/lon9/minerva/pkg/databasetombstone"
)

// databaseTombstoneSweepInterval is how often expired tombstones are looked for. The grace period
// is a week, so an hour's lag is invisible.
const databaseTombstoneSweepInterval = time.Hour

// DatabaseTombstoneSweeper deletes the tombstones whose grace period is over (ADR-0118). No
// object event ever fires for a deleted Database again, so this is a timer, not a reconciler.
// It is a manager Runnable that runs on the leader only.
type DatabaseTombstoneSweeper struct {
	// Client deletes; Reader lists. Reader should bypass the manager's cache, which would
	// otherwise hold an informer over every ConfigMap of every Namespace to find a handful.
	Client client.Client
	Reader client.Reader
	// Now is injectable for tests; nil means time.Now.
	Now func() time.Time
}

func (s *DatabaseTombstoneSweeper) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// NeedLeaderElection keeps two replicas from sweeping at once.
func (s *DatabaseTombstoneSweeper) NeedLeaderElection() bool { return true }

// Start sweeps once at startup and then every interval until ctx ends.
func (s *DatabaseTombstoneSweeper) Start(ctx context.Context) error {
	logger := log.FromContext(ctx).WithName("database-tombstone-sweeper")
	ticker := time.NewTicker(databaseTombstoneSweepInterval)
	defer ticker.Stop()
	for {
		if err := s.Sweep(ctx); err != nil {
			logger.Error(err, "sweeping expired database tombstones; will retry next interval")
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Sweep deletes every expired tombstone. A tombstone that cannot be read is deleted too: it
// cannot serve a restore, and would otherwise sit there for good. One failed delete does not
// stop the others; the first error is returned.
func (s *DatabaseTombstoneSweeper) Sweep(ctx context.Context) error {
	var list corev1.ConfigMapList
	if err := s.Reader.List(ctx, &list, client.MatchingLabels{databasetombstone.Label: "true"}); err != nil {
		return fmt.Errorf("database: list tombstones: %w", err)
	}
	now := s.now()
	var first error
	for i := range list.Items {
		cm := &list.Items[i]
		info, err := databasetombstone.Parse(cm)
		if err == nil && !info.Expired(now) {
			continue
		}
		if err := s.Client.Delete(ctx, cm); client.IgnoreNotFound(err) != nil && first == nil {
			first = fmt.Errorf("database: delete tombstone %s/%s: %w", cm.Namespace, cm.Name, err)
		}
	}
	return first
}
