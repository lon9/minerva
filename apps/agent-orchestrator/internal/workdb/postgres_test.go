package workdb

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// externalPostgres names the variable that points the tests at a running server, as the URL of a role
// that may create databases. Without it they start one with Docker.
const externalPostgres = "MINERVA_TEST_POSTGRES_URL"

const postgresImage = "postgres:18-alpine"

// server is the URL of the server all tests share.
var server string

func TestMain(m *testing.M) {
	os.Exit(func() int {
		server = os.Getenv(externalPostgres)
		if server == "" {
			stop, err := startPostgres()
			if err != nil {
				fmt.Fprintln(os.Stderr, "start Postgres (set "+externalPostgres+" to use a running one):", err)
				return 1
			}
			defer stop()
		}
		return m.Run()
	}())
}

func startPostgres() (stop func(), err error) {
	out, err := exec.Command("docker", "run", "--rm", "--detach", "--publish", "127.0.0.1::5432",
		"--env", "POSTGRES_PASSWORD=test", postgresImage, "-c", "fsync=off").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, out)
	}
	lines := strings.Fields(string(out))
	id := lines[len(lines)-1]
	stop = func() { _ = exec.Command("docker", "rm", "--force", id).Run() }
	address, err := exec.Command("docker", "port", id, "5432/tcp").Output()
	if err != nil {
		stop()
		return nil, err
	}
	server = "postgres://postgres:test@" + strings.TrimSpace(string(address)) + "/postgres?sslmode=disable"
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(200 * time.Millisecond) {
		if err = ping(server); err == nil {
			return stop, nil
		}
		if time.Now().After(deadline) {
			stop()
			return nil, err
		}
	}
}

func ping(url string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return err
	}
	return conn.Close(ctx)
}

// newDatabase returns the URL of an empty database of the test's own.
func newDatabase(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, server)
	if err != nil {
		t.Fatal(err)
	}
	name := "t" + strings.ToLower(rand.Text())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")
		_ = admin.Close(ctx)
	})
	u, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

// roomy are limits that no test reaches by accident.
var roomy = work.DailyLimits{Works: 1000, Tokens: 1_000_000, WorkTokens: 1000}

func openStore(t *testing.T, url string) *Store {
	t.Helper()
	s, err := Open(context.Background(), url, "", roomy, work.Concurrency{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// newStore returns a Store that is ready for use.
func newStore(t *testing.T) *Store {
	t.Helper()
	s := openStore(t, newDatabase(t))
	if err := s.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s
}

// sql changes the database behind the Store's back.
func (s *Store) sql(t *testing.T, statement string, arguments ...any) {
	t.Helper()
	if _, err := s.pool.Exec(context.Background(), statement, arguments...); err != nil {
		t.Fatal(err)
	}
}
