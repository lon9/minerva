// Command migrate-project-db applies db/project/migrations against a
// Postgres instance for local development - Project Service's counterpart
// to scripts/migrate-db (which does the same for IAM's db/migrations).
//
// Usage: go run ./scripts/migrate-project-db <postgres-dsn>
package main

import (
	"fmt"
	"os"

	project "github.com/lon9/minerva/db/project"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: migrate-project-db <postgres-dsn>")
		os.Exit(1)
	}

	if err := project.Migrate(os.Args[1]); err != nil {
		fmt.Fprintf(os.Stderr, "migrate-project-db: %v\n", err)
		os.Exit(1)
	}
}
