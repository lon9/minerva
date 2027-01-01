// Package database implements the `minerva databases` command tree (design
// doc cli-sdk-design.md 6.1/6.3 章's `minerva <service> <resource> <verb>`
// naming) for the Database Service. It is CLI-only UX (flag-to-request
// mapping, confirmation, output formatting) built on top of sdk/go/database;
// it never calls gRPC directly (design doc 1/6.2 章).
package database

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

// NewCommand builds the `minerva databases` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "databases",
		Aliases:       []string{"database"},
		Short:         "Manage managed PostgreSQL Databases, their credentials and backups",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newCreateCommand(f),
		newRestoreCommand(f),
		newGetCommand(f),
		newListCommand(f),
		newUpdateCommand(f),
		newDeleteCommand(f),
		newStopCommand(f),
		newStartCommand(f),
		newConnectionCommand(f),
		newCredentialsCommand(f),
		newBackupsCommand(f),
		newRestorePointsCommand(f),
		newUsageCommand(f),
	)
	return root
}

// planNames is the CLI spelling of each concrete plan, in size order.
var planNames = []string{"nano", "small", "medium"}

func planName(p databasev1.DatabasePlan) string {
	if p == databasev1.DatabasePlan_DATABASE_PLAN_UNSPECIFIED {
		return ""
	}
	return strings.ToLower(strings.TrimPrefix(p.String(), "DATABASE_PLAN_"))
}

func parsePlan(s string) (databasev1.DatabasePlan, error) {
	if v, ok := databasev1.DatabasePlan_value["DATABASE_PLAN_"+strings.ToUpper(s)]; ok && v != 0 {
		return databasev1.DatabasePlan(v), nil
	}
	return 0, fmt.Errorf("invalid --plan %q: want one of %s", s, strings.Join(planNames, ", "))
}
