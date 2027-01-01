package dbconfig_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/dbconfig"
)

func TestMigrateWithContext_returnsTheMigrationResult(t *testing.T) {
	// Arrange
	boom := errors.New("boom")
	var gotURL string

	// Act
	okErr := dbconfig.MigrateWithContext(context.Background(), "postgres://ok", func(u string) error {
		gotURL = u
		return nil
	})
	failErr := dbconfig.MigrateWithContext(context.Background(), "postgres://fail", func(string) error { return boom })

	// Assert
	if okErr != nil || gotURL != "postgres://ok" {
		t.Fatalf("ok case: err = %v, url = %q", okErr, gotURL)
	}
	if !errors.Is(failErr, boom) {
		t.Fatalf("fail case: err = %v, want boom", failErr)
	}
}

func TestMigrateWithContext_doesNotStartWhenTheContextIsAlreadyCancelled(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false

	// Act
	err := dbconfig.MigrateWithContext(ctx, "postgres://x", func(string) error { called = true; return nil })

	// Assert
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if called {
		t.Fatal("migrate ran despite a cancelled context")
	}
}

func TestMigrateWithContext_abandonsABlockedMigrationWhenTheContextIsCancelled(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithCancel(context.Background())
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{})
	go func() { <-started; cancel() }()

	// Act
	done := make(chan error, 1)
	go func() {
		done <- dbconfig.MigrateWithContext(ctx, "postgres://x", func(string) error {
			close(started)
			<-release
			return nil
		})
	}()

	// Assert
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("MigrateWithContext did not return after the context was cancelled")
	}
}

func TestMigrateWithContext_neverCarriesTheDatabasePasswordInTheError(t *testing.T) {
	// Arrange
	for name, dsn := range map[string]string{
		"valid":     "postgres://u:pgs3cret@host:5432/db",
		"malformed": "postgres://u:pgs3cret@host:notaport/db",
		"escaped":   "postgres://u:p%40ss@host:5432/db",
	} {
		t.Run(name, func(t *testing.T) {
			leak := func(u string) error {
				return fmt.Errorf("init migrator: parse %q failed", "pgx5"+u[strings.Index(u, "://"):])
			}

			// Act
			err := dbconfig.MigrateWithContext(context.Background(), dsn, leak)

			// Assert
			if err == nil {
				t.Fatal("want the migration error")
			}
			for _, secret := range []string{"pgs3cret", "p%40ss", "p@ss"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("err = %q carries the password", err)
				}
			}
		})
	}
}

func TestRedactPassword_scrubsThePasswordAndKeepsTheChain(t *testing.T) {
	// Arrange
	root := errors.New("boom")
	err := fmt.Errorf("apply: %w: postgres://u:s3cr%%40t@h/db", root)

	// Act
	got := dbconfig.RedactPassword(err, "pgx5://u:s3cr%40t@h/db")

	// Assert
	if strings.Contains(got.Error(), "s3cr") {
		t.Fatalf("password leaked: %v", got)
	}
	if !errors.Is(got, root) {
		t.Fatalf("chain lost: %v", got)
	}
	if dbconfig.RedactPassword(nil, "pgx5://u:p@h/db") != nil {
		t.Fatal("nil must stay nil")
	}
}
