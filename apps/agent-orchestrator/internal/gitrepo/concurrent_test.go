package gitrepo

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

// Runs that start at the same time all write the shared repository.
func TestSyncAndKeepMayBeCalledAtOnce(t *testing.T) {
	f := newFixture(t)
	first := f.sync(t)
	write(t, filepath.Join(f.upstream, "a.txt"), "two\n", 0o644)
	git(t, f.upstream, "commit", "--quiet", "-am", "two")

	const callers = 8
	errs := make(chan error, 2*callers)
	var calls sync.WaitGroup
	for range callers {
		calls.Go(func() {
			_, err := f.store.Sync(context.Background(), f.remote)
			errs <- err
		})
		calls.Go(func() { errs <- f.store.Keep(context.Background(), f.remote, first) })
	}
	calls.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
}

func TestACanceledRunDoesNotWaitForTheSharedRepository(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	release, err := f.store.lockShared(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	_, syncErr := f.store.Sync(ctx, f.remote)
	keepErr := f.store.Keep(ctx, f.remote, Base{Branch: base.Branch, Commit: "0000000000000000000000000000000000000000"})

	if !errors.Is(syncErr, context.DeadlineExceeded) || !errors.Is(keepErr, context.DeadlineExceeded) {
		t.Errorf("sync: %v, keep: %v", syncErr, keepErr)
	}
}

// A lock that another process holds is gone after a while, so the run is tried again.
func TestALockOfTheSharedRepositoryIsATemporaryFailure(t *testing.T) {
	f := newFixture(t)
	f.sync(t)
	write(t, filepath.Join(f.upstream, "a.txt"), "two\n", 0o644)
	git(t, f.upstream, "commit", "--quiet", "-am", "two")
	write(t, filepath.Join(f.store.SharedRepo(), "refs", "heads", "trunk.lock"), "", 0o644)

	_, err := f.store.Sync(context.Background(), f.remote)

	if err == nil || fault.KindOf(err) != fault.Temporary {
		t.Errorf("err = %v, kind = %v", err, fault.KindOf(err))
	}
}
