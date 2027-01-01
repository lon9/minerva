// Package projects implements `minerva-operator projects ...`
// (docs/design/operator-cli-sdk-design.md 6 章): the Operator-side view of Project
// Service's platform RPCs - Project state and existence checks, owning
// Organizations, the Project deletion pipeline (list, inspect, retry, skip),
// the platform's firing alerts, and the trusted-only quota reservation.
// Workload clusters are `minerva-operator clusters` (package clusters).
package projects

import (
	"fmt"
	"sort"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// NewCommand builds `minerva-operator projects ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "projects", Short: "Inspect Projects across the platform: state, deletions and owners"}
	root.AddCommand(
		newStateCommand(f),
		newMissingCommand(f),
		newOrganizationsCommand(f),
		newDeletionsCommand(f),
		newAlertsCommand(f),
		newQuotaCommand(f),
	)
	return root
}

// stateColumns render the GetProjectStateResponse for cmdutil.Print.
var stateColumns = []cmdutil.Column[*projectv1.GetProjectStateResponse]{
	{Header: "DELETED", Value: func(r *projectv1.GetProjectStateResponse) string { return fmt.Sprint(r.GetDeleted()) }},
	{Header: "CLUSTER_ID", Value: func(r *projectv1.GetProjectStateResponse) string { return r.GetClusterId() }},
}

func newStateCommand(f *opfactory.Factory) *cobra.Command {
	var projectID string
	cmd := &cobra.Command{
		Use:   "state",
		Short: "Show whether a Project is fully deleted and which cluster it runs on",
		Long: "Read-only. Reports deleted=true only for the final DELETED tombstone; a Project still being deleted reports false. " +
			"An unknown project ID reports deleted=false with an empty cluster rather than an error. " +
			"Only succeeds when the credential is an Operator or a registered trusted system service.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			resp, err := client.ProjectPlatform.GetProjectState(cmd.Context(), projectID)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOne(cmd.OutOrStdout(), format, resp, stateColumns)
		},
	}
	cmd.Flags().StringVar(&projectID, "project", "", "Project ID (required)")
	cmd.MarkFlagRequired("project")
	return cmd
}

// missingRow is one missing Project or Environment ID.
type missingRow struct {
	Kind string `json:"kind" yaml:"kind"`
	ID   string `json:"id" yaml:"id"`
}

var missingColumns = []cmdutil.Column[missingRow]{
	{Header: "KIND", Value: func(r missingRow) string { return r.Kind }},
	{Header: "ID", Value: func(r missingRow) string { return r.ID }},
}

func newMissingCommand(f *opfactory.Factory) *cobra.Command {
	var projectIDs, environmentIDs []string
	cmd := &cobra.Command{
		Use:   "missing",
		Short: "List which Project and Environment IDs no longer exist (read-only)",
		Long: "Batch existence check. A Project that is being deleted or was deleted counts as missing. " +
			"At most 500 IDs per list per call. Only succeeds when the credential is an Operator or a registered trusted system service.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			resp, err := client.ProjectPlatform.FindMissingResources(cmd.Context(), projectIDs, environmentIDs)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			rows := make([]missingRow, 0, len(resp.GetMissingProjectIds())+len(resp.GetMissingEnvironmentIds()))
			for _, id := range resp.GetMissingProjectIds() {
				rows = append(rows, missingRow{Kind: "project", ID: id})
			}
			for _, id := range resp.GetMissingEnvironmentIds() {
				rows = append(rows, missingRow{Kind: "environment", ID: id})
			}
			return cmdutil.Print(cmd.OutOrStdout(), format, rows, missingColumns)
		},
	}
	cmd.Flags().StringSliceVar(&projectIDs, "project", nil, "Project ID to check (repeatable or comma-separated)")
	cmd.Flags().StringSliceVar(&environmentIDs, "environment", nil, "Environment ID to check (repeatable or comma-separated)")
	return cmd
}

// organizationRow is one Project's owning Organization.
type organizationRow struct {
	ProjectID      string `json:"projectId" yaml:"projectId"`
	OrganizationID string `json:"organizationId" yaml:"organizationId"`
}

var organizationColumns = []cmdutil.Column[organizationRow]{
	{Header: "PROJECT_ID", Value: func(r organizationRow) string { return r.ProjectID }},
	{Header: "ORGANIZATION_ID", Value: func(r organizationRow) string { return r.OrganizationID }},
}

func newOrganizationsCommand(f *opfactory.Factory) *cobra.Command {
	var projectIDs []string
	cmd := &cobra.Command{
		Use:   "organizations",
		Short: "Resolve the owning Organization of each Project (read-only)",
		Long: "Batch lookup of Project to Organization. Projects whose owner is unknown are omitted. Deleted Projects still resolve. " +
			"At most 500 IDs per call. Only succeeds when the credential is an Operator or a registered trusted system service.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			resp, err := client.ProjectPlatform.GetProjectOrganizations(cmd.Context(), projectIDs)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.Print(cmd.OutOrStdout(), format, organizationRows(resp.GetOrganizationIds()), organizationColumns)
		},
	}
	cmd.Flags().StringSliceVar(&projectIDs, "project", nil, "Project ID to resolve (repeatable or comma-separated)")
	return cmd
}

// organizationRows sorts the map by Project ID so the output is stable. It
// never returns nil, so -o json prints "[]" rather than "null".
func organizationRows(byProject map[string]string) []organizationRow {
	rows := make([]organizationRow, 0, len(byProject))
	for projectID, orgID := range byProject {
		rows = append(rows, organizationRow{ProjectID: projectID, OrganizationID: orgID})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ProjectID < rows[j].ProjectID })
	return rows
}

func newAlertsCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "alerts", Short: "Inspect the alerts firing on the platform"}
	root.AddCommand(newAlertsListCommand(f))
	return root
}

var alertColumns = []cmdutil.Column[*projectv1.FiringAlert]{
	{Header: "NAME", Value: func(a *projectv1.FiringAlert) string { return a.GetName() }},
	{Header: "SEVERITY", Value: func(a *projectv1.FiringAlert) string { return a.GetSeverity() }},
	{Header: "SINCE", Value: func(a *projectv1.FiringAlert) string {
		if a.GetStartTime() == nil {
			return ""
		}
		return a.GetStartTime().AsTime().UTC().Format("2006-01-02T15:04:05Z")
	}},
	{Header: "SUMMARY", Value: func(a *projectv1.FiringAlert) string { return a.GetSummary() }},
}

func newAlertsListCommand(f *opfactory.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the alerts firing now in Alertmanager (read-only)",
		Long:  "Shows alerts that are active and neither silenced nor inhibited, without the always-firing Watchdog heartbeat. Fails with Unimplemented when Project Service has no Alertmanager configured.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			alerts, err := client.ProjectPlatform.ListFiringAlerts(cmd.Context())
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if alerts == nil {
				alerts = []*projectv1.FiringAlert{}
			}
			return cmdutil.Print(cmd.OutOrStdout(), format, alerts, alertColumns)
		},
	}
}

func newQuotaCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "quota", Short: "Quota reservations (trusted system services only)"}
	root.AddCommand(newQuotaReserveCommand(f))
	return root
}

func newQuotaReserveCommand(f *opfactory.Factory) *cobra.Command {
	var projectID, kind string
	var delta int32
	cmd := &cobra.Command{
		Use:   "reserve",
		Short: "Reserve (positive delta) or return (negative delta) quota for a Project",
		Long: "Trusted system services only: the call succeeds only when the credential belongs to a registered trusted system service. " +
			"An Operator credential is refused with PermissionDenied. Normally called by the service that creates the resource, not by hand; " +
			"use this for repairs. Delta 0 is rejected.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if delta == 0 {
				return fmt.Errorf("--delta must not be 0")
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			resp, err := client.ProjectPlatform.ReserveQuota(cmd.Context(), projectID, kind, delta)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, resp, "Reserved %s quota for %s: now %d.\n", kind, projectID, resp.GetReserved())
		},
	}
	cmd.Flags().StringVar(&projectID, "project", "", "Project ID (required)")
	cmd.Flags().StringVar(&kind, "kind", "", "quota kind, currently only \"application\" (required)")
	cmd.Flags().Int32Var(&delta, "delta", 0, "units to reserve (positive) or return (negative) (required)")
	cmd.MarkFlagRequired("project")
	cmd.MarkFlagRequired("kind")
	cmd.MarkFlagRequired("delta")
	return cmd
}
