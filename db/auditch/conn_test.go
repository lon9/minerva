package auditch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"

	chdbtest "github.com/lon9/minerva/db/auditch/dbtest"
)

func TestOpenConnectsAsTheDSNUserToTheDSNDatabase(t *testing.T) {
	// Arrange
	srv, _ := migratedClickHouse(t)
	dsn := srv.DSN(chdbtest.RuntimeUser, chdbtest.RuntimePassword)

	// Act
	conn, err := Open(context.Background(), dsn, nil)

	// Assert
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	var user, database string
	if err := conn.QueryRow(context.Background(), `SELECT currentUser(), currentDatabase()`).Scan(&user, &database); err != nil {
		t.Fatalf("query: %v", err)
	}
	if user != chdbtest.RuntimeUser || database != chdbtest.Database {
		t.Fatalf("connected as %s on %s, want %s on %s", user, database, chdbtest.RuntimeUser, chdbtest.Database)
	}
}

func TestOpenAppliesTheGivenSettingsToInserts(t *testing.T) {
	// Arrange: one replica, so a quorum of 2 cannot be met. The writer wires
	// AUDIT_WRITER_INSERT_QUORUM through these settings.
	srv, _ := migratedClickHouse(t)
	dsn := srv.DSN(chdbtest.RuntimeUser, chdbtest.RuntimePassword)
	quorumOne, err := Open(context.Background(), dsn, clickhouse.Settings{"insert_quorum": 1})
	if err != nil {
		t.Fatalf("Open quorum=1: %v", err)
	}
	t.Cleanup(func() { _ = quorumOne.Close() })
	quorumTwo, err := Open(context.Background(), dsn, clickhouse.Settings{"insert_quorum": 2})
	if err != nil {
		t.Fatalf("Open quorum=2: %v", err)
	}
	t.Cleanup(func() { _ = quorumTwo.Close() })

	// Act
	errOne := insertBatch(context.Background(), quorumOne, nil, eventTime, eventID("A"))
	errTwo := insertBatch(context.Background(), quorumTwo, nil, eventTime, eventID("B"))

	// Assert
	if errOne != nil {
		t.Fatalf("insert with quorum 1: %v", errOne)
	}
	var ex *clickhouse.Exception
	if !errors.As(errTwo, &ex) || ex.Code != clickHouseTooFewLiveReplicas {
		t.Fatalf("insert with quorum 2 on one replica: err = %v, want TOO_FEW_LIVE_REPLICAS", errTwo)
	}
}

func TestOpenRejectsABadPasswordWithoutEchoingTheDSN(t *testing.T) {
	// Arrange
	srv, _ := migratedClickHouse(t)
	const secret = "not-the-real-password"
	dsn := srv.DSN(chdbtest.RuntimeUser, secret)

	// Act
	conn, err := Open(context.Background(), dsn, nil)

	// Assert
	if err == nil {
		_ = conn.Close()
		t.Fatal("Open succeeded with a wrong password")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("error leaks the password: %v", err)
	}
}

func TestOpenRejectsAnUnparsableDSNWithoutEchoingIt(t *testing.T) {
	// Arrange
	const secret = "hunter2"
	dsn := "://user:" + secret + "@host"

	// Act
	conn, err := Open(context.Background(), dsn, nil)

	// Assert
	if err == nil {
		_ = conn.Close()
		t.Fatal("Open succeeded with an unparsable DSN")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("error leaks the DSN: %v", err)
	}
}

func TestOpenFailsFastWhenTheServerIsUnreachable(t *testing.T) {
	// Arrange: nothing listens on port 1.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	// Act
	start := time.Now()
	conn, err := Open(ctx, "clickhouse://u:p@127.0.0.1:1/audit", nil)

	// Assert
	if err == nil {
		_ = conn.Close()
		t.Fatal("Open succeeded against an unreachable server")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("Open took %s, want it bounded by the context", elapsed)
	}
}
