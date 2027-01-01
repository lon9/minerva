package dbmigrate_test

import (
	"strings"
	"testing"

	"github.com/lon9/minerva/db"
	"github.com/lon9/minerva/db/ai"
	"github.com/lon9/minerva/db/audit"
	"github.com/lon9/minerva/db/metering"
	"github.com/lon9/minerva/db/notification"
	"github.com/lon9/minerva/db/organization"
	"github.com/lon9/minerva/db/project"
	"github.com/lon9/minerva/db/pubsub"
	"github.com/lon9/minerva/db/routing"
	"github.com/lon9/minerva/db/secret"
)

// The DSN carries the password and callers log the returned error, so no
// failure path of any service's Migrate may include it. None of these cases
// needs a database: they fail before or while connecting.
func TestMigrateErrorsNeverEchoThePassword(t *testing.T) {
	migrates := map[string]func(string) error{
		"db":              db.Migrate,
		"db/ai":           ai.Migrate,
		"db/audit":        audit.Migrate,
		"db/metering":     metering.Migrate,
		"db/notification": notification.Migrate,
		"db/organization": organization.Migrate,
		"db/project":      project.Migrate,
		"db/pubsub":       pubsub.Migrate,
		"db/routing":      routing.Migrate,
		"db/secret":       secret.Migrate,
	}
	dsns := map[string]string{
		"no scheme":      "user:pgs3cret@host/db",
		"keyword form":   "host=localhost user=u password=pgs3cret dbname=d",
		"unparsable url": "postgres://user:pgs3cret@host:notaport/db",
		"unreachable":    "postgres://user:pgs3cret@127.0.0.1:1/db?sslmode=disable&connect_timeout=2",
	}
	for name, migrate := range migrates {
		for caseName, dsn := range dsns {
			t.Run(name+"/"+caseName, func(t *testing.T) {
				// Act
				err := migrate(dsn)

				// Assert
				if err == nil {
					t.Fatal("Migrate succeeded, want an error")
				}
				if strings.Contains(err.Error(), "pgs3cret") {
					t.Fatalf("error leaks the password: %v", err)
				}
			})
		}
	}
}

func TestMigrateToErrorsNeverEchoThePassword(t *testing.T) {
	// Act
	err := db.MigrateTo("postgres://user:pgs3cret@127.0.0.1:1/db?sslmode=disable&connect_timeout=2", 1)

	// Assert
	if err == nil {
		t.Fatal("MigrateTo succeeded, want an error")
	}
	if strings.Contains(err.Error(), "pgs3cret") {
		t.Fatalf("error leaks the password: %v", err)
	}
}
