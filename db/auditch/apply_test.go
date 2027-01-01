package auditch

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	auditdbtest "github.com/lon9/minerva/db/audit/dbtest"
)

// recordingExec is a fake ClickHouse that records every statement it is asked
// to run, optionally failing or stalling on one of them.
type recordingExec struct {
	mu      sync.Mutex
	queries []string
	failOn  string
	delay   time.Duration
}

func (r *recordingExec) Exec(_ context.Context, query string, _ ...any) error {
	if r.delay > 0 {
		time.Sleep(r.delay)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failOn != "" && strings.Contains(query, r.failOn) {
		return errors.New("simulated clickhouse failure")
	}
	r.queries = append(r.queries, query)
	return nil
}

func (r *recordingExec) executed() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.queries...)
}

func setFailOn(r *recordingExec, s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failOn = s
}

func migrationsFS(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, body := range files {
		fsys["migrations/"+name] = &fstest.MapFile{Data: []byte(body)}
	}
	return fsys
}

func recordedVersions(t *testing.T, pool *pgxpool.Pool) []int64 {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		`SELECT version FROM audit_clickhouse_schema_migrations ORDER BY version`)
	if err != nil {
		t.Fatalf("query recorded versions: %v", err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			t.Fatalf("scan: %v", err)
		}
		out = append(out, v)
	}
	return out
}

const testLockTimeout = 300 * time.Millisecond

func TestApplyRunsPendingMigrationsInVersionOrderAndRecordsEachOne(t *testing.T) {
	// Arrange
	pool := auditdbtest.NewPostgres(t)
	ch := &recordingExec{}
	fsys := migrationsFS(map[string]string{
		"000002_second.sql": "SELECT 2",
		"000001_first.sql":  "SELECT 1",
	})

	// Act
	err := apply(context.Background(), fsys, ch, pool, testLockTimeout)

	// Assert
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if got, want := ch.executed(), []string{"SELECT 1", "SELECT 2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("executed %v, want %v", got, want)
	}
	if got, want := recordedVersions(t, pool), []int64{1, 2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("recorded %v, want %v", got, want)
	}
}

func TestApplyIsIdempotent(t *testing.T) {
	// Arrange
	pool := auditdbtest.NewPostgres(t)
	ch := &recordingExec{}
	fsys := migrationsFS(map[string]string{"000001_first.sql": "SELECT 1"})
	if err := apply(context.Background(), fsys, ch, pool, testLockTimeout); err != nil {
		t.Fatalf("first apply: %v", err)
	}

	// Act
	err := apply(context.Background(), fsys, ch, pool, testLockTimeout)

	// Assert
	if err != nil {
		t.Fatalf("second apply: %v", err)
	}
	if n := len(ch.executed()); n != 1 {
		t.Fatalf("migration executed %d times across two applies, want 1", n)
	}
}

func TestApplyTrimsTrailingSemicolonSoTheFileIsOneStatement(t *testing.T) {
	// Arrange
	pool := auditdbtest.NewPostgres(t)
	ch := &recordingExec{}
	fsys := migrationsFS(map[string]string{"000001_first.sql": "SELECT 1;\n"})

	// Act
	err := apply(context.Background(), fsys, ch, pool, testLockTimeout)

	// Assert
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if got := ch.executed(); len(got) != 1 || got[0] != "SELECT 1" {
		t.Fatalf("executed %q, want [\"SELECT 1\"]", got)
	}
}

func TestApplyDoesNotRecordAFailedMigrationAndRetryRerunsIt(t *testing.T) {
	// Arrange
	pool := auditdbtest.NewPostgres(t)
	ch := &recordingExec{failOn: "SELECT 2"}
	fsys := migrationsFS(map[string]string{
		"000001_first.sql":  "SELECT 1",
		"000002_second.sql": "SELECT 2",
	})

	// Act
	firstErr := apply(context.Background(), fsys, ch, pool, testLockTimeout)

	// Assert: 1 is recorded, 2 is not — and there is no dirty state to clear.
	if firstErr == nil {
		t.Fatal("expected the failing migration to return an error")
	}
	if got, want := recordedVersions(t, pool), []int64{1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("recorded %v, want %v", got, want)
	}

	// Act: the same Job is simply retried once ClickHouse recovers.
	setFailOn(ch, "")
	retryErr := apply(context.Background(), fsys, ch, pool, testLockTimeout)

	// Assert
	if retryErr != nil {
		t.Fatalf("retry: %v", retryErr)
	}
	if got, want := recordedVersions(t, pool), []int64{1, 2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("recorded after retry %v, want %v", got, want)
	}
}

func TestApplyRecoversFromCrashBetweenClickHouseApplyAndRecording(t *testing.T) {
	// Arrange: ClickHouse ran migration 1, then the process died before the
	// version was recorded — reproduced by clearing the recorded row.
	pool := auditdbtest.NewPostgres(t)
	ch := &recordingExec{}
	fsys := migrationsFS(map[string]string{"000001_first.sql": "SELECT 1"})
	if err := apply(context.Background(), fsys, ch, pool, testLockTimeout); err != nil {
		t.Fatalf("first apply: %v", err)
	}
	if _, err := pool.Exec(context.Background(), `TRUNCATE audit_clickhouse_schema_migrations`); err != nil {
		t.Fatalf("simulate crash: %v", err)
	}

	// Act: re-running alone must recover, with no manual step.
	err := apply(context.Background(), fsys, ch, pool, testLockTimeout)

	// Assert
	if err != nil {
		t.Fatalf("recovery apply: %v", err)
	}
	if got, want := recordedVersions(t, pool), []int64{1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("recorded %v, want %v", got, want)
	}
}

func TestApplyRejectsOutOfOrderVersionWithoutRunningAnything(t *testing.T) {
	// Arrange: version 2 is already applied, but a new version 1 appears.
	pool := auditdbtest.NewPostgres(t)
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO audit_clickhouse_schema_migrations (version) VALUES (2)`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	ch := &recordingExec{}
	fsys := migrationsFS(map[string]string{
		"000001_late.sql":   "SELECT 1",
		"000002_second.sql": "SELECT 2",
	})

	// Act
	err := apply(context.Background(), fsys, ch, pool, testLockTimeout)

	// Assert
	if !errors.Is(err, ErrOutOfOrder) {
		t.Fatalf("err = %v, want ErrOutOfOrder", err)
	}
	if n := len(ch.executed()); n != 0 {
		t.Fatalf("executed %d statements, want none", n)
	}
}

func TestApplyRejectsAppliedVersionWithoutAFileWithoutRunningAnything(t *testing.T) {
	// Arrange: version 5 is recorded but no file for it exists.
	pool := auditdbtest.NewPostgres(t)
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO audit_clickhouse_schema_migrations (version) VALUES (5)`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	ch := &recordingExec{}
	fsys := migrationsFS(map[string]string{"000006_next.sql": "SELECT 6"})

	// Act
	err := apply(context.Background(), fsys, ch, pool, testLockTimeout)

	// Assert
	if !errors.Is(err, ErrMissingMigration) {
		t.Fatalf("err = %v, want ErrMissingMigration", err)
	}
	if n := len(ch.executed()); n != 0 {
		t.Fatalf("executed %d statements, want none", n)
	}
}

func TestApplyRejectsMalformedMigrationFileNames(t *testing.T) {
	for _, name := range []string{
		"1_short.sql",          // version must be 6 digits
		"000001_a.up.sql",      // up/down suffixes are not used (up-only)
		"000001_a.down.sql",    // down migrations must not exist
		"README.md",            // stray file
		"000001.sql",           // missing name
		"000001_first.sql.bak", // wrong extension
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			pool := auditdbtest.NewPostgres(t)
			ch := &recordingExec{}
			fsys := migrationsFS(map[string]string{name: "SELECT 1"})

			// Act
			err := apply(context.Background(), fsys, ch, pool, testLockTimeout)

			// Assert
			if !errors.Is(err, ErrInvalidMigrationName) {
				t.Fatalf("err = %v, want ErrInvalidMigrationName", err)
			}
			if n := len(ch.executed()); n != 0 {
				t.Fatalf("executed %d statements, want none", n)
			}
		})
	}
}

func TestApplyRejectsDuplicateVersions(t *testing.T) {
	// Arrange
	pool := auditdbtest.NewPostgres(t)
	ch := &recordingExec{}
	fsys := migrationsFS(map[string]string{
		"000001_a.sql": "SELECT 1",
		"000001_b.sql": "SELECT 2",
	})

	// Act
	err := apply(context.Background(), fsys, ch, pool, testLockTimeout)

	// Assert
	if !errors.Is(err, ErrInvalidMigrationName) {
		t.Fatalf("err = %v, want ErrInvalidMigrationName", err)
	}
}

func TestApplyWaitsOnTheAdvisoryLockAndTimesOutWithoutRunningAnything(t *testing.T) {
	// Arrange: another migrator (a concurrent Job) holds the lock.
	pool := auditdbtest.NewPostgres(t)
	ctx := context.Background()
	holder, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire holder: %v", err)
	}
	defer holder.Release()
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_lock($1)`, advisoryLockKey); err != nil {
		t.Fatalf("hold lock: %v", err)
	}
	ch := &recordingExec{}
	fsys := migrationsFS(map[string]string{"000001_first.sql": "SELECT 1"})

	// Act
	err = apply(ctx, fsys, ch, pool, testLockTimeout)

	// Assert
	if !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("err = %v, want ErrLockTimeout", err)
	}
	if n := len(ch.executed()); n != 0 {
		t.Fatalf("executed %d statements while the lock was held, want none", n)
	}

	// Act: once the other migrator finishes, this one proceeds.
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_unlock($1)`, advisoryLockKey); err != nil {
		t.Fatalf("release lock: %v", err)
	}
	err = apply(ctx, fsys, ch, pool, testLockTimeout)

	// Assert
	if err != nil {
		t.Fatalf("apply after release: %v", err)
	}
}

func TestConcurrentApplyRunsEachMigrationExactlyOnce(t *testing.T) {
	// Arrange
	pool := auditdbtest.NewPostgres(t)
	ch := &recordingExec{delay: 100 * time.Millisecond}
	fsys := migrationsFS(map[string]string{"000001_first.sql": "SELECT 1"})

	// Act
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() {
			errs[i] = apply(context.Background(), fsys, ch, pool, 5*time.Second)
		})
	}
	wg.Wait()

	// Assert
	for i, err := range errs {
		if err != nil {
			t.Fatalf("applier %d: %v", i, err)
		}
	}
	if n := len(ch.executed()); n != 1 {
		t.Fatalf("migration executed %d times by two concurrent appliers, want 1", n)
	}
}

// audit-log-design.md 7章 手順5: an append-only audit store must have no path
// that removes data or schema through this package.
func TestPublicAPIHasNoDownResetOrDropPath(t *testing.T) {
	// Arrange
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read package dir: %v", err)
	}
	var files []*ast.File
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files = append(files, file)
	}
	forbidden := []string{"down", "reset", "drop", "force", "rollback", "truncate", "destroy"}

	// Act
	var exported []string
	for _, file := range files {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.IsExported() {
				exported = append(exported, fn.Name.Name)
			}
		}
	}

	// Assert
	if !contains(exported, "Apply") {
		t.Fatalf("exported functions %v must include Apply", exported)
	}
	for _, name := range exported {
		for _, bad := range forbidden {
			if strings.Contains(strings.ToLower(name), bad) {
				t.Errorf("exported func %q looks like a destructive path (%q)", name, bad)
			}
		}
	}
}

func contains(haystack []string, needle string) bool {
	return slices.Contains(haystack, needle)
}
