package auditrepo_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/db/audit/dbtest"
	"github.com/lon9/minerva/db/auditrepo"
)

var runWatermark = time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)

func TestArchiveRunRepository_NoSucceededRunReportsNoWatermark(t *testing.T) {
	// Arrange
	ctx := context.Background()
	repo := auditrepo.NewArchiveRunRepository(dbtest.NewPostgres(t))

	// Act
	_, ok, err := repo.LatestSucceeded(ctx, "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("LatestSucceeded: %v", err)
	}
	if ok {
		t.Fatal("ok = true, want false when the project has never been archived")
	}
}

func TestArchiveRunRepository_OnlySucceededRunsAdvanceTheWatermark(t *testing.T) {
	// Arrange
	ctx := context.Background()
	repo := auditrepo.NewArchiveRunRepository(dbtest.NewPostgres(t))
	failed, err := repo.Begin(ctx, "proj-1", "bucket-a", runWatermark.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("begin failed run: %v", err)
	}
	if err := repo.Fail(ctx, failed.ID, "storage unreachable"); err != nil {
		t.Fatalf("fail: %v", err)
	}
	ok1, err := repo.Begin(ctx, "proj-1", "bucket-a", runWatermark)
	if err != nil {
		t.Fatalf("begin ok run: %v", err)
	}
	if err := repo.Succeed(ctx, ok1.ID, "hash-"+ok1.ID, "key-1"); err != nil {
		t.Fatalf("succeed: %v", err)
	}
	if _, err := repo.Begin(ctx, "proj-1", "bucket-a", runWatermark.Add(time.Hour)); err != nil { // left running
		t.Fatalf("begin running run: %v", err)
	}

	// Act
	got, ok, err := repo.LatestSucceeded(ctx, "proj-1")

	// Assert
	if err != nil || !ok {
		t.Fatalf("LatestSucceeded = (%v, %v, %v), want a watermark", got, ok, err)
	}
	if !got.Watermark.Equal(runWatermark) {
		t.Fatalf("watermark = %v, want %v (failed and running runs must not count)", got, runWatermark)
	}
}

func TestArchiveRunRepository_WatermarkIsScopedToTheProject(t *testing.T) {
	// Arrange
	ctx := context.Background()
	repo := auditrepo.NewArchiveRunRepository(dbtest.NewPostgres(t))
	run, err := repo.Begin(ctx, "proj-1", "bucket-a", runWatermark)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := repo.Succeed(ctx, run.ID, "hash-"+run.ID, "key-1"); err != nil {
		t.Fatalf("succeed: %v", err)
	}

	// Act
	_, ok, err := repo.LatestSucceeded(ctx, "proj-2")

	// Assert
	if err != nil {
		t.Fatalf("LatestSucceeded: %v", err)
	}
	if ok {
		t.Fatal("proj-2 reports a watermark that belongs to proj-1")
	}
}

func TestArchiveRunRepository_BeginAbandonsAStaleRunningRunOfTheSameProjectOnly(t *testing.T) {
	// Arrange: a crashed job left a running row for proj-1; proj-2 has one too.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := auditrepo.NewArchiveRunRepository(pool)
	stale, err := repo.Begin(ctx, "proj-1", "bucket-a", runWatermark)
	if err != nil {
		t.Fatalf("begin stale: %v", err)
	}
	other, err := repo.Begin(ctx, "proj-2", "bucket-a", runWatermark)
	if err != nil {
		t.Fatalf("begin other: %v", err)
	}

	// Act
	if _, err := repo.Begin(ctx, "proj-1", "bucket-a", runWatermark.Add(time.Hour)); err != nil {
		t.Fatalf("begin next: %v", err)
	}

	// Assert
	status := func(id string) string {
		var s string
		if err := pool.QueryRow(ctx, `SELECT status FROM audit_archive_runs WHERE id = $1`, id).Scan(&s); err != nil {
			t.Fatalf("read status: %v", err)
		}
		return s
	}
	if got := status(stale.ID); got != "failed" {
		t.Fatalf("stale run status = %q, want failed", got)
	}
	if got := status(other.ID); got != "running" {
		t.Fatalf("other project's run status = %q, want running", got)
	}
}

func TestArchiveRunRepository_AnAbandonedRunCannotBeCompletedLater(t *testing.T) {
	// Arrange
	ctx := context.Background()
	repo := auditrepo.NewArchiveRunRepository(dbtest.NewPostgres(t))
	stale, err := repo.Begin(ctx, "proj-1", "bucket-a", runWatermark)
	if err != nil {
		t.Fatalf("begin stale: %v", err)
	}
	if _, err := repo.Begin(ctx, "proj-1", "bucket-a", runWatermark.Add(time.Hour)); err != nil {
		t.Fatalf("begin next: %v", err)
	}

	// Act
	err = repo.Succeed(ctx, stale.ID, "hash-"+stale.ID, "key-1")

	// Assert: a zombie job must not claim a watermark after a newer run took over.
	if !errors.Is(err, auditrepo.ErrArchiveRunNotRunning) {
		t.Fatalf("Succeed on an abandoned run: err = %v, want ErrArchiveRunNotRunning", err)
	}
}

func TestArchiveRunRepository_FailRecordsTheError(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := auditrepo.NewArchiveRunRepository(pool)
	run, err := repo.Begin(ctx, "proj-1", "bucket-a", runWatermark)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}

	// Act
	if err := repo.Fail(ctx, run.ID, "storage unreachable"); err != nil {
		t.Fatalf("fail: %v", err)
	}

	// Assert
	var status, msg string
	var completed *time.Time
	if err := pool.QueryRow(ctx, `SELECT status, error, completed_at FROM audit_archive_runs WHERE id = $1`, run.ID).
		Scan(&status, &msg, &completed); err != nil {
		t.Fatalf("read run: %v", err)
	}
	if status != "failed" || msg != "storage unreachable" || completed == nil {
		t.Fatalf("run = (%q, %q, %v), want failed with the message and completed_at set", status, msg, completed)
	}
}

func TestArchiveRunRepository_RejectsMissingProjectAndUnknownRun(t *testing.T) {
	// Arrange
	ctx := context.Background()
	repo := auditrepo.NewArchiveRunRepository(dbtest.NewPostgres(t))

	// Act / Assert
	if _, err := repo.Begin(ctx, "", "bucket-a", runWatermark); !errors.Is(err, auditrepo.ErrProjectIDRequired) {
		t.Fatalf("Begin without project: err = %v, want ErrProjectIDRequired", err)
	}
	if _, _, err := repo.LatestSucceeded(ctx, ""); !errors.Is(err, auditrepo.ErrProjectIDRequired) {
		t.Fatalf("LatestSucceeded without project: err = %v, want ErrProjectIDRequired", err)
	}
	if err := repo.Succeed(ctx, "no-such-run", "hash", "key-1"); !errors.Is(err, auditrepo.ErrArchiveRunNotRunning) {
		t.Fatalf("Succeed on an unknown run: err = %v, want ErrArchiveRunNotRunning", err)
	}
}

func TestArchiveLocker_ExcludesASecondHolderOfTheSameProjectOnly(t *testing.T) {
	// Arrange
	ctx := context.Background()
	locker := auditrepo.NewArchiveLocker(dbtest.NewPostgres(t))
	release, ok, err := locker.TryLock(ctx, "proj-1")
	if err != nil || !ok {
		t.Fatalf("first TryLock = (%v, %v), want acquired", ok, err)
	}

	// Act
	_, sameOK, sameErr := locker.TryLock(ctx, "proj-1")
	releaseOther, otherOK, otherErr := locker.TryLock(ctx, "proj-2")

	// Assert
	if sameErr != nil || sameOK {
		t.Fatalf("second TryLock on proj-1 = (%v, %v), want not acquired", sameOK, sameErr)
	}
	if otherErr != nil || !otherOK {
		t.Fatalf("TryLock on proj-2 = (%v, %v), want acquired (locks are per project)", otherOK, otherErr)
	}
	releaseOther()

	release()
	releaseAgain, againOK, againErr := locker.TryLock(ctx, "proj-1")
	if againErr != nil || !againOK {
		t.Fatalf("TryLock after release = (%v, %v), want acquired", againOK, againErr)
	}
	releaseAgain()
}

func TestArchiveRunRepository_LatestSucceededCarriesTheChainHead(t *testing.T) {
	// Arrange: the next manifest must link to the newest manifest's hash, in
	// the bucket that run wrote to.
	ctx := context.Background()
	repo := auditrepo.NewArchiveRunRepository(dbtest.NewPostgres(t))
	older, err := repo.Begin(ctx, "proj-1", "bucket-a", runWatermark)
	if err != nil {
		t.Fatalf("begin older: %v", err)
	}
	if err := repo.Succeed(ctx, older.ID, "manifest-hash-1", "key-1"); err != nil {
		t.Fatalf("succeed older: %v", err)
	}
	newer, err := repo.Begin(ctx, "proj-1", "bucket-b", runWatermark.Add(time.Hour))
	if err != nil {
		t.Fatalf("begin newer: %v", err)
	}
	if err := repo.Succeed(ctx, newer.ID, "manifest-hash-2", "key-2"); err != nil {
		t.Fatalf("succeed newer: %v", err)
	}

	// Act
	got, ok, err := repo.LatestSucceeded(ctx, "proj-1")

	// Assert
	if err != nil || !ok {
		t.Fatalf("LatestSucceeded = (%+v, %v, %v), want the newer run", got, ok, err)
	}
	if got.Bucket != "bucket-b" || got.ManifestSHA256 != "manifest-hash-2" || got.KeyID != "key-2" || !got.Watermark.Equal(runWatermark.Add(time.Hour)) {
		t.Fatalf("LatestSucceeded = %+v, want bucket-b / manifest-hash-2 / key-2 / the newer watermark", got)
	}
}

func TestArchiveRunRepository_BeginRequiresABucketAndSucceedAManifestHash(t *testing.T) {
	// Arrange
	ctx := context.Background()
	repo := auditrepo.NewArchiveRunRepository(dbtest.NewPostgres(t))

	// Act / Assert
	if _, err := repo.Begin(ctx, "proj-1", "", runWatermark); !errors.Is(err, auditrepo.ErrArchiveBucketRequired) {
		t.Fatalf("Begin without bucket: err = %v, want ErrArchiveBucketRequired", err)
	}
	run, err := repo.Begin(ctx, "proj-1", "bucket-a", runWatermark)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := repo.Succeed(ctx, run.ID, "", "key-1"); err == nil {
		t.Fatal("Succeed without a manifest hash accepted: the chain would lose its link")
	}
}
