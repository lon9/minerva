package workdb

import (
	"context"
	"errors"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/workplace"
)

// twoStores returns the stores of two processes on one database.
func twoStores(t *testing.T) (*Store, *Store) {
	t.Helper()
	url := newDatabase(t)
	first, second := openStore(t, url), openStore(t, url)
	must(t, first.Migrate(ctx))
	return first, second
}

// waits reports whether the lock is not given out for a while, and gives up the try.
func waits(t *testing.T, s *Store, name work.LockName) bool {
	t.Helper()
	short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	held, err := s.Lock(short, name)
	if err == nil {
		held.Release()
		return false
	}
	if short.Err() == nil {
		t.Fatal(err)
	}
	return true
}

func TestALockIsHeldByOneProcessAtATime(t *testing.T) {
	first, second := twoStores(t)

	held, err := first.Lock(ctx, work.LockMerging)
	must(t, err)

	if !waits(t, second, work.LockMerging) || !waits(t, first, work.LockMerging) {
		t.Error("the lock was given out twice")
	}
	if waits(t, second, work.LockRepository) {
		t.Error("another lock waits for this one")
	}
	must(t, held.Check(ctx))
	held.Release()
	held.Release()
	if waits(t, second, work.LockMerging) {
		t.Error("the released lock is not given out")
	}
}

func TestALockWhoseConnectionIsGoneSaysSo(t *testing.T) {
	first, second := twoStores(t)
	held, err := first.Lock(ctx, work.LockMerging)
	must(t, err)
	defer held.Release()

	second.sql(t, `SELECT pg_terminate_backend(pid, 5000) FROM pg_locks WHERE locktype = 'advisory' AND granted AND pid <> pg_backend_pid()`)

	if err := held.Check(ctx); err == nil {
		t.Error("a lock that is gone passes its check")
	}
}

func TestOneProcessLeadsAndAnotherTakesOver(t *testing.T) {
	first, second := twoStores(t)

	leads := func(s *Store) bool {
		t.Helper()
		leading, err := s.Lead(ctx)
		must(t, err)
		return leading
	}

	if !leads(first) || leads(second) || !leads(first) {
		t.Fatal("not one of them leads")
	}
	first.Close()
	// The server ends the session a moment after the connection is closed.
	deadline := time.Now().Add(5 * time.Second)
	for !leads(second) {
		if time.Now().After(deadline) {
			t.Fatal("nobody took over")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// running adds work and a run of it for each id.
func running(t *testing.T, s *Store, ids ...string) {
	t.Helper()
	for _, id := range ids {
		add(t, s, "w-"+id)
		claim(t, s, id)
	}
}

func TestTheSlotsOfTwoProcessesAreCountedTogether(t *testing.T) {
	first, second := twoStores(t)
	for _, s := range []*Store{first, second} {
		s.concurrency = work.Concurrency{Works: 2, Unasked: 1, Workspaces: 3}
	}
	running(t, first, "r1", "r2")

	take := func(s *Store, run, slot string) bool {
		t.Helper()
		taken, err := s.TakeSlot(ctx, run, slot)
		must(t, err)
		return taken
	}
	if !take(first, "r1", "a") || !take(second, "r2", "b") || !take(second, "r2", "c") {
		t.Fatal("there are three slots")
	}
	// The answer may have been lost: asked again, the run is told that it has it, though none is free.
	if !take(first, "r1", "a") {
		t.Error("a slot that is taken is not given to its run again")
	}
	if take(first, "r1", "d") {
		t.Error("a fourth slot was given out")
	}
	must(t, second.FreeSlot(ctx, "a"))
	must(t, second.FreeSlot(ctx, "a"))
	if !take(first, "r1", "d") {
		t.Error("the freed slot is not given out")
	}
}

func TestTheSlotsOfARunThatIsGivenUpAreFree(t *testing.T) {
	first, second := twoStores(t)
	for _, s := range []*Store{first, second} {
		s.concurrency = work.Concurrency{Works: 2, Unasked: 1, Workspaces: 1}
	}
	running(t, first, "r1", "r2")
	taken, err := first.TakeSlot(ctx, "r1", "a")
	must(t, err)
	if !taken {
		t.Fatal("no slot")
	}

	first.sql(t, `UPDATE runs SET lease_until = now() WHERE id = 'r1'`)
	if _, err := second.Expire(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := first.TakeSlot(ctx, "r1", "b"); !errors.Is(err, work.ErrLeaseLost) {
		t.Errorf("a run that was given up takes a slot: %v", err)
	}
	if taken, err := second.TakeSlot(ctx, "r2", "c"); err != nil || !taken {
		t.Errorf("taken = %v, err = %v", taken, err)
	}
}

func TestWithoutANumberOfWorkspacesSlotsAreNotBounded(t *testing.T) {
	s := newStore(t)
	running(t, s, "r1")

	for _, slot := range []string{"a", "b", "c"} {
		if taken, err := s.TakeSlot(ctx, "r1", slot); err != nil || !taken {
			t.Fatalf("taken = %v, err = %v", taken, err)
		}
	}
}

// Two processes on one Volume bring the shared repository up to date at once.
func TestTwoProcessesFetchIntoOneSharedRepository(t *testing.T) {
	first, second := twoStores(t)
	origin, volume := t.TempDir(), t.TempDir()
	for _, args := range [][]string{
		{"init", "--quiet", "--initial-branch=main"},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "--quiet", "--allow-empty", "-m", "first"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", origin}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	var repositories []*gitrepo.Store
	for _, s := range []*Store{first, second} {
		repository, err := gitrepo.New(volume, t.TempDir())
		must(t, err)
		repository.LockWith(func(ctx context.Context) (func(), error) {
			held, err := s.Lock(ctx, work.LockRepository)
			if err != nil {
				return nil, err
			}
			return held.Release, nil
		})
		repositories = append(repositories, repository)
	}

	var fetches sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		fetches.Go(func() {
			_, err := repositories[i%2].Sync(ctx, codehost.Remote{URL: origin})
			errs <- err
		})
	}
	fetches.Wait()
	close(errs)

	for err := range errs {
		must(t, err)
	}
}

// A run that lost its lease may still be opening a workplace while another process removes what it left.
func TestAWorkplaceRecordedAfterItWasRemovedIsStillLeftOver(t *testing.T) {
	s := newStore(t)
	running(t, s, "r1")
	task := workplace.Workplace{TaskID: "task"}
	must(t, s.AddPlace(ctx, "r1", task))
	s.sql(t, `UPDATE runs SET lease_until = now()`)
	if _, err := s.Expire(ctx); err != nil {
		t.Fatal(err)
	}
	must(t, s.RemovePlace(ctx, "r1", task))

	must(t, s.AddPlace(ctx, "r1", workplace.Workplace{TaskID: "task", WorkspaceID: "workspace"}))

	left, err := s.Leftovers(ctx)
	must(t, err)
	if len(left) != 1 || left[0].Place.WorkspaceID != "workspace" {
		t.Errorf("leftovers = %+v", left)
	}
}
