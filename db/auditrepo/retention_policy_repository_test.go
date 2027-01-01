package auditrepo_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/audit/dbtest"
	"github.com/lon9/minerva/db/auditrepo"
	"github.com/lon9/minerva/pkg/etag"
)

func TestRetentionPolicyRepository_GetReturnsDefaultsWhenNothingIsConfigured(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := auditrepo.NewRetentionPolicyRepository(pool)

	// Act
	got, err := repo.Get(ctx, "proj-unset")

	// Assert
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.ProjectID != "proj-unset" || got.RetentionClass != auditrepo.DefaultRetentionClass || got.ArchiveEnabled {
		t.Fatalf("get = %+v, want defaults (90d, archive off) for proj-unset", got)
	}
	if auditrepo.DefaultRetentionClass != "90d" {
		t.Fatalf("DefaultRetentionClass = %q, want 90d (audit-log-design.md 4.2節)", auditrepo.DefaultRetentionClass)
	}

	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_retention_policies`).Scan(&rows); err != nil {
		t.Fatalf("count: %v", err)
	}
	if rows != 0 {
		t.Fatalf("rows = %d, want 0 (reading the default must not persist it)", rows)
	}
}

func TestRetentionPolicyRepository_UpsertThenGetRoundTrips(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := auditrepo.NewRetentionPolicyRepository(pool)

	// Act
	saved, err := upsert(ctx, repo, auditrepo.RetentionPolicy{
		ProjectID: "proj-1", RetentionClass: "365d", ArchiveEnabled: true, ArchiveBucket: "bucket",
	})
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	got, err := repo.Get(ctx, "proj-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}

	// Assert
	if saved.UpdatedAt.IsZero() {
		t.Fatal("upsert returned a zero UpdatedAt, want the stored timestamp")
	}
	if got != saved {
		t.Fatalf("get = %+v, want %+v", got, saved)
	}
	if got.RetentionClass != "365d" || !got.ArchiveEnabled {
		t.Fatalf("get = %+v, want 365d with archive enabled", got)
	}
}

func TestRetentionPolicyRepository_UpsertOverwritesTheExistingRowAndAdvancesUpdatedAt(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := auditrepo.NewRetentionPolicyRepository(pool)
	first, err := upsert(ctx, repo, auditrepo.RetentionPolicy{ProjectID: "proj-1", RetentionClass: "30d", ArchiveEnabled: true, ArchiveBucket: "bucket"})
	if err != nil {
		t.Fatalf("first upsert: %v", err)
	}

	// Act
	second, err := upsert(ctx, repo, auditrepo.RetentionPolicy{ProjectID: "proj-1", RetentionClass: "90d", ArchiveEnabled: false, ArchiveBucket: "bucket"})
	if err != nil {
		t.Fatalf("second upsert: %v", err)
	}

	// Assert
	if second.RetentionClass != "90d" || second.ArchiveEnabled {
		t.Fatalf("second = %+v, want 90d with archive disabled", second)
	}
	if !second.UpdatedAt.After(first.UpdatedAt) {
		t.Fatalf("UpdatedAt %v not after %v", second.UpdatedAt, first.UpdatedAt)
	}
	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_retention_policies`).Scan(&rows); err != nil {
		t.Fatalf("count: %v", err)
	}
	if rows != 1 {
		t.Fatalf("rows = %d, want 1 (project_id is the primary key)", rows)
	}
}

func TestRetentionPolicyRepository_UpsertRejectsAnUnknownRetentionClassWithoutStoringIt(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := auditrepo.NewRetentionPolicyRepository(pool)

	// Act
	_, err := upsert(ctx, repo, auditrepo.RetentionPolicy{ProjectID: "proj-1", RetentionClass: "7d"})

	// Assert
	if !errors.Is(err, auditrepo.ErrInvalidRetentionClass) {
		t.Fatalf("err = %v, want ErrInvalidRetentionClass", err)
	}
	got, err := repo.Get(ctx, "proj-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.RetentionClass != auditrepo.DefaultRetentionClass {
		t.Fatalf("stored class = %q, want the default (nothing stored)", got.RetentionClass)
	}
}

func TestRetentionPolicyRepository_RejectsAnEmptyProjectID(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := auditrepo.NewRetentionPolicyRepository(pool)

	// Act
	_, getErr := repo.Get(ctx, "")
	_, upsertErr := upsert(ctx, repo, auditrepo.RetentionPolicy{RetentionClass: "90d"})

	// Assert
	if !errors.Is(getErr, auditrepo.ErrProjectIDRequired) {
		t.Fatalf("get err = %v, want ErrProjectIDRequired", getErr)
	}
	if !errors.Is(upsertErr, auditrepo.ErrProjectIDRequired) {
		t.Fatalf("upsert err = %v, want ErrProjectIDRequired", upsertErr)
	}
}

func TestRetentionPolicyRepository_WorksInsideACallerManagedTransaction(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	repo := auditrepo.NewRetentionPolicyRepository(tx)

	// Act
	if _, err := upsert(ctx, repo, auditrepo.RetentionPolicy{ProjectID: "proj-tx", RetentionClass: "30d"}); err != nil {
		t.Fatalf("upsert in tx: %v", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("rollback: %v", err)
	}

	// Assert
	got, err := auditrepo.NewRetentionPolicyRepository(pool).Get(ctx, "proj-tx")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.RetentionClass != auditrepo.DefaultRetentionClass {
		t.Fatalf("class = %q, want default (the rolled-back upsert must not be visible)", got.RetentionClass)
	}
}

func TestRetentionPolicyRepository_DisableArchiveTurnsArchiveOffAndKeepsTheRetentionClass(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := auditrepo.NewRetentionPolicyRepository(pool)
	if _, err := upsert(ctx, repo, auditrepo.RetentionPolicy{ProjectID: "proj-1", RetentionClass: "365d", ArchiveEnabled: true, ArchiveBucket: "bucket"}); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	// Act
	err := repo.DisableArchive(ctx, "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("disable archive: %v", err)
	}
	got, err := repo.Get(ctx, "proj-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.ArchiveEnabled || got.RetentionClass != "365d" {
		t.Fatalf("get = %+v, want archive off and the 365d class untouched", got)
	}
}

func TestRetentionPolicyRepository_DisableArchiveIsIdempotentAndLeavesUpdatedAtAloneOnceOff(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := auditrepo.NewRetentionPolicyRepository(pool)
	if _, err := upsert(ctx, repo, auditrepo.RetentionPolicy{ProjectID: "proj-1", RetentionClass: "30d", ArchiveEnabled: true, ArchiveBucket: "bucket"}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := repo.DisableArchive(ctx, "proj-1"); err != nil {
		t.Fatalf("first disable: %v", err)
	}
	afterFirst, err := repo.Get(ctx, "proj-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}

	// Act
	err = repo.DisableArchive(ctx, "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("second disable: %v", err)
	}
	afterSecond, err := repo.Get(ctx, "proj-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if afterSecond != afterFirst {
		t.Fatalf("after repeat = %+v, want %+v (a repeat must change nothing)", afterSecond, afterFirst)
	}
}

func TestRetentionPolicyRepository_DisableArchiveCreatesNoRowForAnUnconfiguredProject(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := auditrepo.NewRetentionPolicyRepository(pool)

	// Act
	err := repo.DisableArchive(ctx, "proj-never-configured")

	// Assert
	if err != nil {
		t.Fatalf("disable archive: %v", err)
	}
	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_retention_policies`).Scan(&rows); err != nil {
		t.Fatalf("count: %v", err)
	}
	if rows != 0 {
		t.Fatalf("rows = %d, want 0 (a deleted project must not gain a policy row)", rows)
	}
}

func TestRetentionPolicyRepository_DisableArchiveOnlyTouchesTheGivenProject(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := auditrepo.NewRetentionPolicyRepository(pool)
	for _, id := range []string{"proj-1", "proj-2"} {
		if _, err := upsert(ctx, repo, auditrepo.RetentionPolicy{ProjectID: id, RetentionClass: "90d", ArchiveEnabled: true, ArchiveBucket: "bucket"}); err != nil {
			t.Fatalf("upsert %s: %v", id, err)
		}
	}

	// Act
	err := repo.DisableArchive(ctx, "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("disable archive: %v", err)
	}
	other, err := repo.Get(ctx, "proj-2")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !other.ArchiveEnabled {
		t.Fatalf("proj-2 = %+v, want archive still enabled", other)
	}
}

func TestRetentionPolicyRepository_DisableArchiveRejectsAnEmptyProjectID(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)
	repo := auditrepo.NewRetentionPolicyRepository(pool)

	// Act
	err := repo.DisableArchive(context.Background(), "")

	// Assert
	if !errors.Is(err, auditrepo.ErrProjectIDRequired) {
		t.Fatalf("err = %v, want ErrProjectIDRequired", err)
	}
}

func TestRetentionPolicyRepository_UpsertStoresTheArchiveBucketAndGetReturnsIt(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := auditrepo.NewRetentionPolicyRepository(pool)

	// Act
	saved, err := upsert(ctx, repo, auditrepo.RetentionPolicy{
		ProjectID: "proj-1", RetentionClass: "90d", ArchiveEnabled: true, ArchiveBucket: "audit-archive",
	})
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	got, err := repo.Get(ctx, "proj-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}

	// Assert
	if saved.ArchiveBucket != "audit-archive" || got != saved {
		t.Fatalf("saved = %+v, got = %+v, want the bucket stored and read back", saved, got)
	}
}

func TestRetentionPolicyRepository_UpsertRejectsEnablingArchiveWithoutABucket(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := auditrepo.NewRetentionPolicyRepository(pool)

	// Act
	_, err := upsert(ctx, repo, auditrepo.RetentionPolicy{ProjectID: "proj-1", RetentionClass: "90d", ArchiveEnabled: true})

	// Assert
	if !errors.Is(err, auditrepo.ErrArchiveBucketRequired) {
		t.Fatalf("err = %v, want ErrArchiveBucketRequired", err)
	}
	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_retention_policies`).Scan(&rows); err != nil {
		t.Fatalf("count: %v", err)
	}
	if rows != 0 {
		t.Fatalf("rows = %d, want 0 (a rejected policy must not be stored)", rows)
	}
}

func TestRetentionPolicyRepository_DatabaseRefusesAnEnabledArchiveWithAnEmptyBucket(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)

	// Act: bypass the repository to prove the invariant lives in the schema too.
	_, err := pool.Exec(ctx,
		`INSERT INTO audit_retention_policies (project_id, archive_enabled, archive_bucket) VALUES ('proj-1', true, '')`)

	// Assert
	if err == nil {
		t.Fatal("insert succeeded, want a CHECK violation for archive_enabled with an empty bucket")
	}
}

func TestRetentionPolicyRepository_UpsertRejectsChangingTheBucketWhileArchiveIsEnabled(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := auditrepo.NewRetentionPolicyRepository(pool)
	if _, err := upsert(ctx, repo, auditrepo.RetentionPolicy{
		ProjectID: "proj-1", RetentionClass: "90d", ArchiveEnabled: true, ArchiveBucket: "bucket-a",
	}); err != nil {
		t.Fatalf("enable: %v", err)
	}

	// Act
	_, err := upsert(ctx, repo, auditrepo.RetentionPolicy{
		ProjectID: "proj-1", RetentionClass: "30d", ArchiveEnabled: true, ArchiveBucket: "bucket-b",
	})

	// Assert
	if !errors.Is(err, auditrepo.ErrArchiveBucketLocked) {
		t.Fatalf("err = %v, want ErrArchiveBucketLocked", err)
	}
	got, _ := repo.Get(ctx, "proj-1")
	if got.ArchiveBucket != "bucket-a" || got.RetentionClass != "90d" {
		t.Fatalf("stored = %+v, want the rejected update to change nothing", got)
	}
}

func TestRetentionPolicyRepository_UpsertAllowsChangingTheBucketWhileArchiveIsDisabled(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := auditrepo.NewRetentionPolicyRepository(pool)
	if _, err := upsert(ctx, repo, auditrepo.RetentionPolicy{
		ProjectID: "proj-1", RetentionClass: "90d", ArchiveEnabled: true, ArchiveBucket: "bucket-a",
	}); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if err := repo.DisableArchive(ctx, "proj-1"); err != nil {
		t.Fatalf("disable: %v", err)
	}

	// Act: re-enable pointing at a different bucket.
	saved, err := upsert(ctx, repo, auditrepo.RetentionPolicy{
		ProjectID: "proj-1", RetentionClass: "90d", ArchiveEnabled: true, ArchiveBucket: "bucket-b",
	})

	// Assert
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if saved.ArchiveBucket != "bucket-b" || !saved.ArchiveEnabled {
		t.Fatalf("saved = %+v, want bucket-b enabled", saved)
	}
}

func TestRetentionPolicyRepository_UpsertAllowsKeepingTheSameBucketWhileEnabled(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := auditrepo.NewRetentionPolicyRepository(pool)
	if _, err := upsert(ctx, repo, auditrepo.RetentionPolicy{
		ProjectID: "proj-1", RetentionClass: "90d", ArchiveEnabled: true, ArchiveBucket: "bucket-a",
	}); err != nil {
		t.Fatalf("enable: %v", err)
	}

	// Act
	saved, err := upsert(ctx, repo, auditrepo.RetentionPolicy{
		ProjectID: "proj-1", RetentionClass: "365d", ArchiveEnabled: true, ArchiveBucket: "bucket-a",
	})

	// Assert
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if saved.RetentionClass != "365d" || saved.ArchiveBucket != "bucket-a" {
		t.Fatalf("saved = %+v, want 365d on bucket-a", saved)
	}
}

func TestRetentionPolicyRepository_DisableArchiveKeepsTheBucket(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repo := auditrepo.NewRetentionPolicyRepository(pool)
	if _, err := upsert(ctx, repo, auditrepo.RetentionPolicy{
		ProjectID: "proj-1", RetentionClass: "90d", ArchiveEnabled: true, ArchiveBucket: "bucket-a",
	}); err != nil {
		t.Fatalf("enable: %v", err)
	}

	// Act
	if err := repo.DisableArchive(ctx, "proj-1"); err != nil {
		t.Fatalf("disable: %v", err)
	}

	// Assert
	got, _ := repo.Get(ctx, "proj-1")
	if got.ArchiveEnabled || got.ArchiveBucket != "bucket-a" {
		t.Fatalf("got = %+v, want archive off with bucket-a remembered", got)
	}
}

func TestRetentionPolicyRepository_ListArchiveEnabledReturnsOnlyEnabledProjectsInProjectOrder(t *testing.T) {
	// Arrange
	ctx := context.Background()
	repo := auditrepo.NewRetentionPolicyRepository(dbtest.NewPostgres(t))
	for _, p := range []auditrepo.RetentionPolicy{
		{ProjectID: "proj-b", RetentionClass: "90d", ArchiveEnabled: true, ArchiveBucket: "bucket-b"},
		{ProjectID: "proj-off", RetentionClass: "90d"},
		{ProjectID: "proj-a", RetentionClass: "365d", ArchiveEnabled: true, ArchiveBucket: "bucket-a"},
	} {
		if _, err := upsert(ctx, repo, p); err != nil {
			t.Fatalf("upsert %s: %v", p.ProjectID, err)
		}
	}

	// Act
	got, err := repo.ListArchiveEnabled(ctx)

	// Assert
	if err != nil {
		t.Fatalf("ListArchiveEnabled: %v", err)
	}
	if len(got) != 2 || got[0].ProjectID != "proj-a" || got[0].ArchiveBucket != "bucket-a" || got[1].ProjectID != "proj-b" || got[1].ArchiveBucket != "bucket-b" {
		t.Fatalf("ListArchiveEnabled = %+v, want proj-a then proj-b with their buckets", got)
	}
}

func TestRetentionPolicyRepository_ListArchiveEnabledIsEmptyWhenNoneIsEnabled(t *testing.T) {
	// Arrange
	ctx := context.Background()
	repo := auditrepo.NewRetentionPolicyRepository(dbtest.NewPostgres(t))
	if _, err := upsert(ctx, repo, auditrepo.RetentionPolicy{ProjectID: "proj-off", RetentionClass: "90d"}); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	// Act
	got, err := repo.ListArchiveEnabled(ctx)

	// Assert
	if err != nil || len(got) != 0 {
		t.Fatalf("ListArchiveEnabled = (%+v, %v), want an empty list", got, err)
	}
}

// upsert stores p over whatever the project currently has.
func upsert(ctx context.Context, r *auditrepo.RetentionPolicyRepository, p auditrepo.RetentionPolicy) (auditrepo.RetentionPolicy, error) {
	var current auditrepo.RetentionPolicy
	if p.ProjectID != "" {
		var err error
		if current, err = r.Get(ctx, p.ProjectID); err != nil {
			return auditrepo.RetentionPolicy{}, err
		}
	}
	return r.Upsert(ctx, p, current)
}

// The values the caller's etag was checked against are part of the write, for a
// stored policy and for one that did not exist when it was read.
func TestRetentionPolicyRepository_UpsertRefusesAChangedPolicy(t *testing.T) {
	ctx := context.Background()
	r := auditrepo.NewRetentionPolicyRepository(dbtest.NewPostgres(t))
	readDefault, err := r.Get(ctx, "proj-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if _, err := r.Upsert(ctx, auditrepo.RetentionPolicy{ProjectID: "proj-1", RetentionClass: "30d"}, readDefault); err != nil {
		t.Fatalf("first Upsert: %v", err)
	}

	_, err = r.Upsert(ctx, auditrepo.RetentionPolicy{ProjectID: "proj-1", RetentionClass: "365d"}, readDefault)

	if !errors.Is(err, etag.ErrMismatch) {
		t.Fatalf("Upsert = %v, want etag.ErrMismatch", err)
	}
}
