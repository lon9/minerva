// Command migrate-db applies db/migrations against a Postgres instance for
// local development (db/dbtest.NewPostgres does the same thing for tests,
// but there was no standalone entrypoint for a long-lived dev database).
//
// Usage: go run ./scripts/migrate-db <postgres-dsn>
package main

import (
	"fmt"
	"os"

	"github.com/lon9/minerva/db"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: migrate-db <postgres-dsn>")
		os.Exit(1)
	}

	if err := db.Migrate(os.Args[1]); err != nil {
		fmt.Fprintf(os.Stderr, "migrate-db: %v\n", err)
		os.Exit(1)
	}
}
