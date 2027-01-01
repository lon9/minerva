package dbtestutil

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestDatabaseURL(t *testing.T) {
	tests := []struct {
		name    string
		admin   string
		dbName  string
		want    string
		wantErr bool
	}{
		{
			name:   "replaces the database of a URL",
			admin:  "postgres://u:p@host:5432/postgres?sslmode=disable",
			dbName: "iam_test_ab12",
			want:   "postgres://u:p@host:5432/iam_test_ab12?sslmode=disable",
		},
		{
			name:   "adds the database to a URL that has none",
			admin:  "postgres://u:p@host:5432?sslmode=disable",
			dbName: "x",
			want:   "postgres://u:p@host:5432/x?sslmode=disable",
		},
		{
			name:    "rejects a value that is not a URL",
			admin:   "host=localhost user=u",
			dbName:  "x",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := databaseURL(tt.admin, tt.dbName)
			if (err != nil) != tt.wantErr {
				t.Fatalf("databaseURL error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("databaseURL = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestUniqueDatabaseNameKeepsThePrefixAndDiffers(t *testing.T) {
	a, b := uniqueDatabaseName("iam_test"), uniqueDatabaseName("iam_test")
	if a == b {
		t.Fatalf("two names are equal: %q", a)
	}
	if len(a) > 63 {
		t.Errorf("name %q is longer than a Postgres identifier (63)", a)
	}
	if a[:9] != "iam_test_" {
		t.Errorf("name %q does not start with the prefix", a)
	}
}

func TestExternalServerGivesEachTestItsOwnDatabase(t *testing.T) {
	if os.Getenv(ExternalPostgresEnv) == "" {
		t.Skipf("%s is not set", ExternalPostgresEnv)
	}
	migrate := func(dsn string) error {
		pool, err := pgxpool.New(context.Background(), dsn)
		if err != nil {
			return err
		}
		defer pool.Close()
		_, err = pool.Exec(context.Background(), "CREATE TABLE marker (id int)")
		return err
	}

	first := NewPostgres(t, "ext_test", migrate)
	second := NewPostgres(t, "ext_test", migrate)

	var firstDB, secondDB string
	if err := first.QueryRow(context.Background(), "SELECT current_database()").Scan(&firstDB); err != nil {
		t.Fatal(err)
	}
	if err := second.QueryRow(context.Background(), "SELECT current_database()").Scan(&secondDB); err != nil {
		t.Fatal(err)
	}
	if firstDB == secondDB {
		t.Fatalf("both tests got database %q", firstDB)
	}
}
