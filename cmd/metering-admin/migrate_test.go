package main

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/observability"
)

func TestExecute_refusesArgumentsItDoesNotKnow(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"unknown command", []string{"archive"}},
		{"migrate with an argument", []string{"migrate", "--force"}},
		{"two commands", []string{"migrate", "migrate"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := execute(context.Background(), observability.NewLogger(&bytes.Buffer{}), tt.args, func(string) string { return "" })

			require.ErrorIs(t, err, errUsage)
		})
	}
}

func TestExecute_migrateRequiresOnlyTheDatabaseURL(t *testing.T) {
	// The Job gets no Hydra credentials or source addresses, so it must not demand them.
	err := execute(context.Background(), observability.NewLogger(&bytes.Buffer{}), []string{"migrate"}, func(string) string { return "" })

	require.ErrorContains(t, err, "METERING_ADMIN_DATABASE_URL")
	require.NotContains(t, err.Error(), "HYDRA")
}

func TestExecute_migrateRejectsAnUnusableDSN(t *testing.T) {
	getenv := func(k string) string {
		if k == "METERING_ADMIN_DATABASE_URL" {
			return "not-a-dsn"
		}
		return ""
	}

	err := execute(context.Background(), observability.NewLogger(&bytes.Buffer{}), []string{"migrate"}, getenv)

	require.ErrorContains(t, err, "no scheme")
}

func TestExecute_migrateNeverEchoesAKeywordFormPassword(t *testing.T) {
	// A keyword-form DSN has no URL userinfo for the redactor to find, so the
	// migrate error must not quote the DSN at all.
	getenv := func(k string) string {
		if k == "METERING_ADMIN_DATABASE_URL" {
			return "host=localhost user=u password=pgs3cret dbname=d"
		}
		return ""
	}

	err := execute(context.Background(), observability.NewLogger(&bytes.Buffer{}), []string{"migrate"}, getenv)

	require.Error(t, err)
	require.NotContains(t, err.Error(), "pgs3cret")
}
