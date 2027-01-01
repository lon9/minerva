// Package dbtest starts a disposable single-node ClickHouse (with its
// built-in Keeper) for Audit Log Service's integration tests. It loads the
// exact config shipped under deploy/dev/compose/clickhouse/ (macros, cluster definition,
// Keeper, and the three least-privilege users of audit-log-design.md 4.4節),
// so the tests exercise the real local/small-scale topology rather than a
// test-only stand-in.
package dbtest

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const image = "clickhouse/clickhouse-server:26.9-alpine"

// The users and passwords below are the local/test values declared in
// deploy/dev/compose/clickhouse/users.d/audit_users.xml. Production credentials come from
// the deployment's secret store, never from this file.
const (
	Database = "audit"

	AdminUser     = "admin_test"
	AdminPassword = "admin_test"

	MigrateUser     = "audit_migrate"
	MigratePassword = "audit_migrate"
	RuntimeUser     = "audit_runtime"
	RuntimePassword = "audit_runtime"
	PruneUser       = "audit_prune"
	PrunePassword   = "audit_prune"
)

const readyTimeout = 90 * time.Second

// Server is a running ClickHouse container.
type Server struct {
	addr string
}

// Addr is the host:port of the native protocol endpoint.
func (s *Server) Addr() string { return s.addr }

// DSN is a clickhouse:// DSN for the given user, defaulting to the audit
// database — the same shape as AUDIT_CLICKHOUSE_DSN.
func (s *Server) DSN(user, password string) string {
	dsn := url.URL{
		Scheme: "clickhouse",
		User:   url.UserPassword(user, password),
		Host:   s.addr,
		Path:   "/" + Database,
	}
	return dsn.String()
}

// Conn opens a connection authenticated as the given user. The connection is
// closed automatically via t.Cleanup.
func (s *Server) Conn(t testing.TB, user, password string) driver.Conn {
	t.Helper()
	conn, err := clickhouse.Open(&clickhouse.Options{
		Addr: []string{s.addr},
		Auth: clickhouse.Auth{Username: user, Password: password},
	})
	if err != nil {
		t.Fatalf("dbtest: open clickhouse connection as %s: %v", user, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// NewClickHouse starts a disposable ClickHouse and waits until it (and its
// Keeper) accept queries. The container is torn down via t.Cleanup.
func NewClickHouse(t testing.TB) *Server {
	t.Helper()
	ctx := context.Background()

	req := testcontainers.ContainerRequest{
		Image:        image,
		ExposedPorts: []string{"9000/tcp"},
		Env: map[string]string{
			"CLICKHOUSE_USER":     AdminUser,
			"CLICKHOUSE_PASSWORD": AdminPassword,
		},
		Files: []testcontainers.ContainerFile{
			configFile("config.d/cluster.xml"),
			configFile("users.d/audit_users.xml"),
		},
		WaitingFor: wait.ForListeningPort("9000/tcp").WithStartupTimeout(readyTimeout),
	}
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		t.Fatalf("dbtest: start clickhouse container: %v", err)
	}
	t.Cleanup(func() {
		if err := container.Terminate(context.Background()); err != nil {
			t.Logf("dbtest: terminate clickhouse container: %v", err)
		}
	})

	host, err := container.Host(ctx)
	if err != nil {
		t.Fatalf("dbtest: container host: %v", err)
	}
	port, err := container.MappedPort(ctx, "9000/tcp")
	if err != nil {
		t.Fatalf("dbtest: mapped port: %v", err)
	}
	s := &Server{addr: fmt.Sprintf("%s:%s", host, port.Port())}
	s.waitReady(t)
	return s
}

// waitReady polls until the server answers queries as the admin user. The
// listening port opens before the entrypoint finishes user setup.
func (s *Server) waitReady(t testing.TB) {
	t.Helper()
	conn, err := clickhouse.Open(&clickhouse.Options{
		Addr: []string{s.addr},
		Auth: clickhouse.Auth{Username: AdminUser, Password: AdminPassword},
	})
	if err != nil {
		t.Fatalf("dbtest: open readiness connection: %v", err)
	}
	defer conn.Close()

	deadline := time.Now().Add(readyTimeout)
	var lastErr error
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		lastErr = conn.Exec(ctx, "SELECT 1")
		cancel()
		if lastErr == nil {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("dbtest: clickhouse not ready within %s: %v", readyTimeout, lastErr)
}

// configFile maps deploy/dev/compose/clickhouse/<rel> into /etc/clickhouse-server/<rel>.
func configFile(rel string) testcontainers.ContainerFile {
	_, thisFile, _, _ := runtime.Caller(0)
	repoRoot := filepath.Join(filepath.Dir(thisFile), "..", "..", "..")
	return testcontainers.ContainerFile{
		HostFilePath:      filepath.Join(repoRoot, "deploy", "dev", "compose", "clickhouse", rel),
		ContainerFilePath: "/etc/clickhouse-server/" + rel,
		FileMode:          0o644,
	}
}
