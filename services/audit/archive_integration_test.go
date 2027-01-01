package audit

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"

	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/db/auditrepo"
	"github.com/lon9/minerva/pkg/auditarchive"
)

// These scenarios run the archiver over the real ClickHouse (recorded_at is
// assigned by the server, not by the test), the real Postgres run/lock
// repositories, and an in-memory object store standing in for the tenant bucket.
// The archive margin is tiny and the tests sleep past it, so "now" is real.

const integrationMargin = 150 * time.Millisecond

func realArchiver(t *testing.T, s *stack, store ArchiveObjectStore, signer auditarchive.Signer) *Archiver {
	t.Helper()
	return NewArchiver(s.repo, auditrepo.NewArchiveRunRepository(s.pool), auditrepo.NewArchiveLocker(s.pool), store, signer, s.policies,
		ArchiverConfig{Margin: integrationMargin, PageSize: 2, MaxEventsPerObject: 3})
}

// pastTheMargin waits until everything inserted so far is older than the margin.
func pastTheMargin() { time.Sleep(2 * integrationMargin) }

// archiveInto turns the project's archive on with bucket, the way a tenant would:
// to move an enabled project to another bucket it must be turned off first (4.5節).
func archiveInto(t *testing.T, s *stack, project, bucket string) {
	t.Helper()
	ctx := context.Background()
	current, err := s.policies.Get(ctx, project)
	if err != nil {
		t.Fatalf("read policy of %s: %v", project, err)
	}
	if current.ArchiveEnabled && current.ArchiveBucket != bucket {
		current.ArchiveEnabled = false
		if _, err := upsertPolicy(ctx, s.policies, current); err != nil {
			t.Fatalf("turn archive off for %s: %v", project, err)
		}
	}
	if _, err := upsertPolicy(ctx, s.policies, auditrepo.RetentionPolicy{
		ProjectID: project, RetentionClass: "90d", ArchiveEnabled: true, ArchiveBucket: bucket,
	}); err != nil {
		t.Fatalf("turn archive on for %s: %v", project, err)
	}
}

func archiveSeed(t *testing.T, s *stack, project, token string, ns ...int) {
	t.Helper()
	events := make([]auditchrepo.Event, len(ns))
	for i, n := range ns {
		events[i] = auditchrepo.Event{ID: eventID(n), ProjectID: project, OccurredAt: time.Now().UTC()}
	}
	seed(t, s, token, events...)
}

func TestArchiveAgainstRealStores(t *testing.T) {
	s := newStack(t)
	scenarios := map[string]func(*testing.T, *stack){
		"exports a project's events and the chain verifies":       testArchiveExportsAndVerifies,
		"a later run exports only what was recorded since":        testArchiveNextRunExportsOnlyNewEvents,
		"never exports another project's events":                  testArchiveIsScopedToTheProject,
		"a storage failure loses nothing and the retry delivers":  testArchiveFailureThenRetryDeliversEverything,
		"a project locked by another job is reported busy":        testArchiveBusyWhenLockHeld,
		"runs of different buckets form separate verified chains": testArchiveBucketChangeStartsANewChain,
		"nothing is written once the project's archive is off":    testArchiveWritesNothingAfterTheProjectTurnsItOff,
		"project deletion waits for a run in flight":              testArchiveProjectDeletionWaitsForARunInFlight,
	}
	for name, run := range scenarios {
		t.Run(name, func(t *testing.T) { run(t, s) })
	}
}

func testArchiveExportsAndVerifies(t *testing.T, s *stack) {
	// Arrange
	const project = "it-archive-basic"
	h := newArchiveHarness()
	archiveInto(t, s, project, "bucket")
	archiveSeed(t, s, project, "basic-1", 1, 2, 3, 4, 5)
	pastTheMargin()

	// Act
	res, err := realArchiver(t, s, h.store, h.signer).ArchiveProject(context.Background(), project)

	// Assert
	if err != nil {
		t.Fatalf("ArchiveProject: %v", err)
	}
	if res.Events != 5 || len(res.Objects) != 2 {
		t.Fatalf("result = %+v, want 5 events over 2 objects (3 per object)", res)
	}
	if err := auditarchive.VerifyChain(h.store.chain(t, "bucket"), h.keys, h.store.hasher("bucket")); err != nil {
		t.Fatalf("VerifyChain: %v", err)
	}
	if got := lineIDs(h.store.lines(t)); len(got) != 5 || got[0] != eventID(1) {
		t.Fatalf("exported ids = %v, want all 5 oldest-recorded first", got)
	}
}

func testArchiveNextRunExportsOnlyNewEvents(t *testing.T, s *stack) {
	// Arrange
	const project = "it-archive-incremental"
	h := newArchiveHarness()
	archiveInto(t, s, project, "bucket")
	a := realArchiver(t, s, h.store, h.signer)
	archiveSeed(t, s, project, "inc-1", 1, 2)
	pastTheMargin()
	if _, err := a.ArchiveProject(context.Background(), project); err != nil {
		t.Fatalf("first run: %v", err)
	}

	// Act
	archiveSeed(t, s, project, "inc-2", 3)
	pastTheMargin()
	res, err := a.ArchiveProject(context.Background(), project)

	// Assert
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if res.Events != 1 {
		t.Fatalf("second run exported %d events, want only the 1 recorded since", res.Events)
	}
	chain := h.store.chain(t, "bucket")
	if len(chain) != 2 {
		t.Fatalf("manifests = %d, want 2", len(chain))
	}
	if err := auditarchive.VerifyChain(chain, h.keys, h.store.hasher("bucket")); err != nil {
		t.Fatalf("VerifyChain: %v", err)
	}
	seen := map[string]int{}
	for _, id := range lineIDs(h.store.lines(t)) {
		seen[id]++
	}
	for _, n := range []int{1, 2, 3} {
		if seen[eventID(n)] != 1 {
			t.Fatalf("event %d exported %d times, want exactly once; all = %v", n, seen[eventID(n)], seen)
		}
	}
}

func testArchiveIsScopedToTheProject(t *testing.T, s *stack) {
	// Arrange
	h := newArchiveHarness()
	archiveInto(t, s, "it-archive-mine", "bucket")
	archiveSeed(t, s, "it-archive-mine", "scope-1", 1)
	archiveSeed(t, s, "it-archive-theirs", "scope-2", 2)
	pastTheMargin()

	// Act
	if _, err := realArchiver(t, s, h.store, h.signer).ArchiveProject(context.Background(), "it-archive-mine"); err != nil {
		t.Fatalf("ArchiveProject: %v", err)
	}

	// Assert
	if got := lineIDs(h.store.lines(t)); len(got) != 1 || got[0] != eventID(1) {
		t.Fatalf("exported ids = %v, want only the project's own event", got)
	}
}

func testArchiveFailureThenRetryDeliversEverything(t *testing.T, s *stack) {
	// Arrange
	const project = "it-archive-retry"
	h := newArchiveHarness()
	archiveInto(t, s, project, "bucket")
	a := realArchiver(t, s, h.store, h.signer)
	archiveSeed(t, s, project, "retry-1", 1, 2)
	pastTheMargin()
	h.store.fails = true

	// Act
	_, firstErr := a.ArchiveProject(context.Background(), project)
	h.store.fails = false
	_, retryErr := a.ArchiveProject(context.Background(), project)

	// Assert
	if firstErr == nil {
		t.Fatal("first run succeeded despite the storage failure")
	}
	if retryErr != nil {
		t.Fatalf("retry: %v", retryErr)
	}
	if got := lineIDs(h.store.lines(t)); len(got) != 2 {
		t.Fatalf("exported ids = %v, want both events after the retry", got)
	}
	if err := auditarchive.VerifyChain(h.store.chain(t, "bucket"), h.keys, h.store.hasher("bucket")); err != nil {
		t.Fatalf("VerifyChain after a failed run: %v", err)
	}
	var failed, succeeded int
	rows, err := s.pool.Query(context.Background(), `SELECT status FROM audit_archive_runs WHERE project_id = $1`, project)
	if err != nil {
		t.Fatalf("read runs: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		if err := rows.Scan(&status); err != nil {
			t.Fatalf("scan: %v", err)
		}
		switch status {
		case "failed":
			failed++
		case "succeeded":
			succeeded++
		}
	}
	if failed != 1 || succeeded != 1 {
		t.Fatalf("runs: %d failed, %d succeeded, want 1 and 1", failed, succeeded)
	}
}

func testArchiveBusyWhenLockHeld(t *testing.T, s *stack) {
	// Arrange
	const project = "it-archive-busy"
	h := newArchiveHarness()
	archiveInto(t, s, project, "bucket")
	archiveSeed(t, s, project, "busy-1", 1)
	pastTheMargin()
	release, ok, err := auditrepo.NewArchiveLocker(s.pool).TryLock(context.Background(), project)
	if err != nil || !ok {
		t.Fatalf("take the lock: (%v, %v)", ok, err)
	}
	defer release()

	// Act
	_, archiveErr := realArchiver(t, s, h.store, h.signer).ArchiveProject(context.Background(), project)

	// Assert
	if !errors.Is(archiveErr, ErrArchiveBusy) {
		t.Fatalf("err = %v, want ErrArchiveBusy", archiveErr)
	}
	if len(h.store.puts) != 0 {
		t.Fatal("a busy project must not be written to")
	}
}

func testArchiveBucketChangeStartsANewChain(t *testing.T, s *stack) {
	// Arrange
	const project = "it-archive-bucket-change"
	h := newArchiveHarness()
	a := realArchiver(t, s, h.store, h.signer)
	archiveInto(t, s, project, "bucket-old")
	archiveSeed(t, s, project, "bc-1", 1)
	pastTheMargin()
	if _, err := a.ArchiveProject(context.Background(), project); err != nil {
		t.Fatalf("first run: %v", err)
	}
	archiveSeed(t, s, project, "bc-2", 2)
	pastTheMargin()
	archiveInto(t, s, project, "bucket-new")

	// Act
	if _, err := a.ArchiveProject(context.Background(), project); err != nil {
		t.Fatalf("second run: %v", err)
	}

	// Assert
	for _, bucket := range []string{"bucket-old", "bucket-new"} {
		chain := h.store.chain(t, bucket)
		if len(chain) != 1 {
			t.Fatalf("%s manifests = %d, want 1", bucket, len(chain))
		}
		if err := auditarchive.VerifyChain(chain, h.keys, h.store.hasher(bucket)); err != nil {
			t.Fatalf("VerifyChain(%s): %v", bucket, err)
		}
	}
	oldHead := h.store.chain(t, "bucket-old")[0].Hash()
	m, _ := h.store.chain(t, "bucket-new")[0].Decode()
	if m.PreviousBucket != "bucket-old" || m.PreviousBucketManifestSHA256 != oldHead {
		t.Fatalf("new chain names (%q, %q), want the old bucket's final manifest %q", m.PreviousBucket, m.PreviousBucketManifestSHA256, oldHead)
	}
}

func testArchiveWritesNothingAfterTheProjectTurnsItOff(t *testing.T, s *stack) {
	// Arrange: the job lists the project while archive is on; deletion then turns it off.
	const project = "it-archive-off"
	h := newArchiveHarness()
	archiveInto(t, s, project, "bucket")
	archiveSeed(t, s, project, "off-1", 1)
	pastTheMargin()
	if err := s.policies.DisableArchive(context.Background(), project); err != nil {
		t.Fatalf("DisableArchive: %v", err)
	}

	// Act
	res, err := realArchiver(t, s, h.store, h.signer).ArchiveProject(context.Background(), project)

	// Assert
	if err != nil {
		t.Fatalf("ArchiveProject: %v", err)
	}
	if !res.Skipped || len(h.store.puts) != 0 {
		t.Fatalf("result = %+v with %d puts, want a skip and no write to the bucket", res, len(h.store.puts))
	}
}

func testArchiveProjectDeletionWaitsForARunInFlight(t *testing.T, s *stack) {
	// Arrange: a run holds the project's lock.
	const project = "it-archive-deleting"
	archiveInto(t, s, project, "bucket")
	locker := auditrepo.NewArchiveLocker(s.pool)
	release, ok, err := locker.TryLock(context.Background(), project)
	if err != nil || !ok {
		t.Fatalf("take the lock: (%v, %v)", ok, err)
	}
	server := NewServiceOperatorServer(s.policies, locker)

	// Act
	during, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), onProjectDeletedAs(trustedSystemServiceHeaders, project)))
	if err != nil {
		t.Fatalf("OnProjectDeleted during a run: %v", err)
	}
	release()
	after, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), onProjectDeletedAs(trustedSystemServiceHeaders, project)))
	if err != nil {
		t.Fatalf("OnProjectDeleted after the run: %v", err)
	}

	// Assert
	if during.GetStatus() != serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS {
		t.Fatalf("status during the run = %v, want IN_PROGRESS", during.GetStatus())
	}
	if after.GetStatus() != serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE {
		t.Fatalf("status after the run = %v, want DONE", after.GetStatus())
	}
	if p, err := s.policies.Get(context.Background(), project); err != nil || p.ArchiveEnabled {
		t.Fatalf("policy = %+v, err = %v, want archive turned off", p, err)
	}
}
