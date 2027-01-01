// Package auditch owns Audit Log Service's ClickHouse schema: the embedded
// migrations under migrations/ and the Apply function that applies them.
//
// It is deliberately NOT built on golang-migrate's ClickHouse driver or goose
// (audit-log-design.md 7章「検討した代替案と結論」): neither has a lock, a
// cluster mode, or a replicated version table, and golang-migrate's dirty-flag
// protocol cannot be retried after a partial failure. Instead the applied
// versions and the lock live in Postgres (db/audit), and a version is recorded
// only AFTER its ClickHouse DDL succeeded. Every DDL is idempotent, so a crash
// between the two steps is recovered by simply running Apply again.
//
// audit_events is append-only (4.4節): the only schema-changing entry point is
// Apply. There is no down, reset, force, or drop path. Open (conn.go) only
// dials ClickHouse; what a connection may do is decided by the user in its DSN.
package auditch

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

const migrationsDir = "migrations"

// advisoryLockKey serialises concurrent appliers (e.g. two migrate Jobs) via a
// session-level Postgres advisory lock. It is the ASCII bytes "AUDITCH1".
const advisoryLockKey int64 = 0x4155444954434831

const (
	// defaultLockTimeout bounds how long Apply waits for another applier.
	defaultLockTimeout = 2 * time.Minute
	lockPollInterval   = 100 * time.Millisecond
	unlockTimeout      = 5 * time.Second
)

var (
	// ErrOutOfOrder is returned when an unapplied migration has a lower
	// version than one already applied.
	ErrOutOfOrder = errors.New("auditch: unapplied migration is older than an applied one")
	// ErrMissingMigration is returned when a version is recorded as applied
	// but has no migration file.
	ErrMissingMigration = errors.New("auditch: applied migration has no file")
	// ErrInvalidMigrationName is returned for a file that does not match
	// NNNNNN_name.sql, or a version used by more than one file.
	ErrInvalidMigrationName = errors.New("auditch: invalid migration file name")
	// ErrLockTimeout is returned when another applier holds the lock for
	// longer than the wait limit.
	ErrLockTimeout = errors.New("auditch: timed out waiting for the migration lock")
)

// Executor runs one DDL statement against ClickHouse. clickhouse-go's
// driver.Conn satisfies it. The connection must belong to the migration user
// (audit-log-design.md 4.4節), never the runtime user.
type Executor interface {
	Exec(ctx context.Context, query string, args ...any) error
}

// Apply applies every pending embedded migration to ClickHouse, in version
// order, recording each version in Postgres (state) once its DDL succeeded.
// state must be a pool for the db/audit database. It is safe to run from
// several processes at once and safe to re-run after any failure.
func Apply(ctx context.Context, ch Executor, state *pgxpool.Pool) error {
	return apply(ctx, embeddedMigrations, ch, state, defaultLockTimeout)
}

type migration struct {
	version int64
	name    string
	path    string
}

var migrationName = regexp.MustCompile(`^(\d{6})_[a-z0-9_]+\.sql$`)

func apply(ctx context.Context, fsys fs.FS, ch Executor, state *pgxpool.Pool, lockTimeout time.Duration) error {
	migrations, err := loadMigrations(fsys)
	if err != nil {
		return err
	}

	conn, err := state.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("auditch: acquire state connection: %w", err)
	}
	defer conn.Release()

	if err := acquireLock(ctx, conn, lockTimeout); err != nil {
		return err
	}
	defer releaseLock(ctx, conn)

	applied, err := appliedVersions(ctx, conn)
	if err != nil {
		return err
	}
	pending, err := planPending(migrations, applied)
	if err != nil {
		return err
	}
	for _, m := range pending {
		if err := run(ctx, fsys, ch, conn, m); err != nil {
			return err
		}
	}
	return nil
}

func loadMigrations(fsys fs.FS) ([]migration, error) {
	entries, err := fs.ReadDir(fsys, migrationsDir)
	if err != nil {
		return nil, fmt.Errorf("auditch: read migrations: %w", err)
	}
	seen := map[int64]string{}
	var out []migration
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if e.IsDir() || m == nil {
			return nil, fmt.Errorf("%w: %q (want NNNNNN_name.sql)", ErrInvalidMigrationName, e.Name())
		}
		version, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%w: %q: %v", ErrInvalidMigrationName, e.Name(), err)
		}
		if prev, dup := seen[version]; dup {
			return nil, fmt.Errorf("%w: version %d used by both %q and %q", ErrInvalidMigrationName, version, prev, e.Name())
		}
		seen[version] = e.Name()
		out = append(out, migration{version: version, name: e.Name(), path: migrationsDir + "/" + e.Name()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	return out, nil
}

// acquireLock takes the session-level advisory lock, polling until it is free.
// It polls with pg_try_advisory_lock rather than blocking in pg_advisory_lock
// because cancelling a blocked query closes the pgx connection.
func acquireLock(ctx context.Context, conn *pgxpool.Conn, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		var got bool
		if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, advisoryLockKey).Scan(&got); err != nil {
			return fmt.Errorf("auditch: acquire migration lock: %w", err)
		}
		if got {
			return nil
		}
		if !time.Now().Add(lockPollInterval).Before(deadline) {
			return fmt.Errorf("%w (waited %s)", ErrLockTimeout, timeout)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("auditch: waiting for migration lock: %w", ctx.Err())
		case <-time.After(lockPollInterval):
		}
	}
}

// releaseLock frees the advisory lock even if ctx was cancelled. If it cannot
// be sure the lock is released it ends the session instead of returning the
// connection to the pool still holding the lock.
func releaseLock(ctx context.Context, conn *pgxpool.Conn) {
	uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), unlockTimeout)
	defer cancel()
	var released bool
	if err := conn.QueryRow(uctx, `SELECT pg_advisory_unlock($1)`, advisoryLockKey).Scan(&released); err != nil || !released {
		_ = conn.Hijack().Close(uctx)
	}
}

func appliedVersions(ctx context.Context, conn *pgxpool.Conn) (map[int64]bool, error) {
	rows, err := conn.Query(ctx, `SELECT version FROM audit_clickhouse_schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("auditch: read applied versions: %w", err)
	}
	defer rows.Close()
	applied := map[int64]bool{}
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("auditch: scan applied version: %w", err)
		}
		applied[v] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auditch: read applied versions: %w", err)
	}
	return applied, nil
}

// planPending returns the unapplied migrations in ascending order, or an error
// (before anything is executed) if the applied history and the files disagree.
func planPending(migrations []migration, applied map[int64]bool) ([]migration, error) {
	have := make(map[int64]bool, len(migrations))
	for _, m := range migrations {
		have[m.version] = true
	}
	var maxApplied int64
	for v := range applied {
		if !have[v] {
			return nil, fmt.Errorf("%w: version %d", ErrMissingMigration, v)
		}
		maxApplied = max(maxApplied, v)
	}
	var pending []migration
	for _, m := range migrations {
		if applied[m.version] {
			continue
		}
		if m.version < maxApplied {
			return nil, fmt.Errorf("%w: %s (highest applied is %d)", ErrOutOfOrder, m.name, maxApplied)
		}
		pending = append(pending, m)
	}
	return pending, nil
}

// run executes one migration file as a single statement, then records it. The
// record comes strictly after the DDL succeeds: if the process dies between
// the two, the version stays unrecorded and the next Apply re-runs the
// (idempotent) DDL.
func run(ctx context.Context, fsys fs.FS, ch Executor, conn *pgxpool.Conn, m migration) error {
	body, err := fs.ReadFile(fsys, m.path)
	if err != nil {
		return fmt.Errorf("auditch: read %s: %w", m.name, err)
	}
	stmt := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(string(body)), ";"))
	if stmt == "" {
		return fmt.Errorf("%w: %s is empty", ErrInvalidMigrationName, m.name)
	}
	if err := ch.Exec(ctx, stmt); err != nil {
		return fmt.Errorf("auditch: apply %s: %w", m.name, err)
	}
	if _, err := conn.Exec(ctx,
		`INSERT INTO audit_clickhouse_schema_migrations (version) VALUES ($1)`, m.version); err != nil {
		return fmt.Errorf("auditch: %s applied to ClickHouse but not recorded (re-run to recover): %w", m.name, err)
	}
	return nil
}
