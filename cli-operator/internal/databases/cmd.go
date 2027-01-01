// Package databases implements `minerva-operator databases ...`
// (database-service-design.md 5.1): the Operator-side view of Databases across
// every Project, and the forced stop used for abuse and capacity response.
package databases

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	"github.com/lon9/minerva/sdk/go/status"
)

var columns = []cmdutil.Column[*databasev1.DatabaseSummary]{
	{Header: "DATABASE_ID", Value: func(d *databasev1.DatabaseSummary) string { return d.GetDatabaseId() }},
	{Header: "PROJECT_ID", Value: func(d *databasev1.DatabaseSummary) string { return d.GetProjectId() }},
	{Header: "ENVIRONMENT_ID", Value: func(d *databasev1.DatabaseSummary) string { return d.GetEnvironmentId() }},
	{Header: "CLUSTER", Value: func(d *databasev1.DatabaseSummary) string { return d.GetClusterId() }},
	{Header: "DISPLAY_NAME", Value: func(d *databasev1.DatabaseSummary) string { return d.GetDisplayName() }},
	{Header: "VERSION", Value: func(d *databasev1.DatabaseSummary) string { return d.GetVersion() }},
	{Header: "PLAN", Value: func(d *databasev1.DatabaseSummary) string { return enumName(d.GetPlan().String(), "DATABASE_PLAN_") }},
	{Header: "STORAGE_GB", Value: func(d *databasev1.DatabaseSummary) string { return fmt.Sprintf("%d", d.GetStorageGb()) }},
	{Header: "HA", Value: func(d *databasev1.DatabaseSummary) string { return fmt.Sprintf("%t", d.GetHighAvailability()) }},
	{Header: "SUSPENDED", Value: func(d *databasev1.DatabaseSummary) string { return fmt.Sprintf("%t", d.GetSuspended()) }},
	{Header: "STATUS", Value: func(d *databasev1.DatabaseSummary) string { return status.Label(d.GetPhase()) }},
	{Header: "CREATED_AT", Value: func(d *databasev1.DatabaseSummary) string { return cmdutil.FormatTime(d.GetCreateTime()) }},
}

// enumName strips the proto enum prefix, so DATABASE_PHASE_READY prints as READY.
func enumName(full, prefix string) string {
	return strings.TrimPrefix(full, prefix)
}

// NewCommand builds `minerva-operator databases ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "databases", Short: "Inspect and stop Databases across every Project"}
	root.AddCommand(newListCommand(f), newForceStopCommand(f))
	return root
}

func newListCommand(f *opfactory.Factory) *cobra.Command {
	var project string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Databases across every Project and workload cluster",
		Long: "Lists Databases of every Project on every workload cluster, for capacity and abuse review. " +
			"An unreachable cluster is an error, never a shorter list.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.DatabasePlatform.ListDatabasesAcrossProjects(cmd.Context(), project), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, columns)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "only this Project's Databases")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newForceStopCommand(f *opfactory.Factory) *cobra.Command {
	var projectID, environmentID, databaseID, reason string
	var yes bool
	cmd := &cobra.Command{
		Use:   "force-stop",
		Short: "Hibernate a Database regardless of its owner's wishes",
		Long: "Stops the Database for abuse or capacity response. The owner can start it again. The reason goes to the " +
			"owning Project's audit log so the tenant can see why it was stopped.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(reason) == "" {
				return fmt.Errorf("--reason must not be empty")
			}
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Force-stop database %q?", databaseID))
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(out, "Aborted.")
				return nil
			}

			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.DatabasePlatform.ForceStopDatabase(cmd.Context(), projectID, environmentID, databaseID, reason); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &databasev1.ForceStopDatabaseResponse{}, "Force-stopped database %q.\n", databaseID)
		},
	}
	cmd.Flags().StringVar(&projectID, "project", "", "Project that owns the Database (required)")
	cmd.Flags().StringVar(&environmentID, "environment", "", "Environment the Database belongs to (required)")
	cmd.Flags().StringVar(&databaseID, "database", "", "Database to stop (required)")
	cmd.Flags().StringVar(&reason, "reason", "", "why the Database is stopped; goes to the owning Project's audit log (required)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	cmd.MarkFlagRequired("project")
	cmd.MarkFlagRequired("environment")
	cmd.MarkFlagRequired("database")
	cmd.MarkFlagRequired("reason")
	return cmd
}
