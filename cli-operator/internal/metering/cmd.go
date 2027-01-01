// Package metering implements `minerva-operator metering ...`
// (metering-service-design.md 6.2, ADR-0123): the Operator-side reads of usage
// across Organizations and Projects, the audited full export, and the health of
// the usage collectors. All times are UTC.
package metering

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
)

const (
	granularityHour = "hour"
	granularityDay  = "day"
)

// projectTotal flattens one Project's meter totals into a table row for
// organization-usage --by-project.
type projectTotal struct {
	projectID string
	total     *meteringv1.MeterTotal
}

var totalColumns = []cmdutil.Column[*meteringv1.MeterTotal]{
	{Header: "METER", Value: func(m *meteringv1.MeterTotal) string { return m.GetMeter() }},
	{Header: "UNIT", Value: func(m *meteringv1.MeterTotal) string { return m.GetUnit() }},
	{Header: "QUANTITY", Value: func(m *meteringv1.MeterTotal) string { return quantityText(m.Quantity) }},
	{Header: "INCOMPLETE_HOURS", Value: func(m *meteringv1.MeterTotal) string { return fmt.Sprint(m.GetIncompleteHours()) }},
}

var projectTotalColumns = []cmdutil.Column[projectTotal]{
	{Header: "PROJECT_ID", Value: func(p projectTotal) string { return p.projectID }},
	{Header: "METER", Value: func(p projectTotal) string { return p.total.GetMeter() }},
	{Header: "UNIT", Value: func(p projectTotal) string { return p.total.GetUnit() }},
	{Header: "QUANTITY", Value: func(p projectTotal) string { return quantityText(p.total.Quantity) }},
	{Header: "INCOMPLETE_HOURS", Value: func(p projectTotal) string { return fmt.Sprint(p.total.GetIncompleteHours()) }},
}

var acrossColumns = []cmdutil.Column[*meteringv1.ProjectMeterUsage]{
	{Header: "PROJECT_ID", Value: func(p *meteringv1.ProjectMeterUsage) string { return p.GetProjectId() }},
	{Header: "ORGANIZATION_ID", Value: func(p *meteringv1.ProjectMeterUsage) string { return p.GetOrganizationId() }},
	{Header: "QUANTITY", Value: func(p *meteringv1.ProjectMeterUsage) string { return quantityText(p.Quantity) }},
	{Header: "INCOMPLETE_HOURS", Value: func(p *meteringv1.ProjectMeterUsage) string { return fmt.Sprint(p.GetIncompleteHours()) }},
}

var recordColumns = []cmdutil.Column[*meteringv1.UsageRecord]{
	{Header: "PROJECT_ID", Value: func(r *meteringv1.UsageRecord) string { return r.GetProjectId() }},
	{Header: "ORGANIZATION_ID", Value: func(r *meteringv1.UsageRecord) string { return r.GetOrganizationId() }},
	{Header: "CLUSTER_ID", Value: func(r *meteringv1.UsageRecord) string { return r.GetClusterId() }},
	{Header: "SERVICE", Value: func(r *meteringv1.UsageRecord) string { return r.GetService() }},
	{Header: "METER", Value: func(r *meteringv1.UsageRecord) string { return r.GetMeter() }},
	{Header: "PERIOD_START", Value: func(r *meteringv1.UsageRecord) string { return cmdutil.FormatTime(r.GetPeriodStartTime()) }},
	{Header: "QUANTITY", Value: func(r *meteringv1.UsageRecord) string { return quantityText(r.Quantity) }},
	{Header: "UNIT", Value: func(r *meteringv1.UsageRecord) string { return r.GetUnit() }},
	{Header: "COMPLETE", Value: func(r *meteringv1.UsageRecord) string { return fmt.Sprint(r.GetComplete()) }},
	{Header: "INCOMPLETE_HOURS", Value: func(r *meteringv1.UsageRecord) string { return fmt.Sprint(r.GetIncompleteHours()) }},
}

var collectorColumns = []cmdutil.Column[*meteringv1.CollectorSourceStatus]{
	{Header: "SOURCE", Value: func(s *meteringv1.CollectorSourceStatus) string { return s.GetSource() }},
	{Header: "LAST_OK_PERIOD", Value: func(s *meteringv1.CollectorSourceStatus) string {
		return cmdutil.FormatTime(s.GetLastOkPeriodStartTime())
	}},
	{Header: "LAG_SECONDS", Value: func(s *meteringv1.CollectorSourceStatus) string { return int64Text(s.LagSeconds) }},
	{Header: "FAILED_PERIODS", Value: func(s *meteringv1.CollectorSourceStatus) string {
		return fmt.Sprint(len(s.GetFailedPeriodStartTimes()))
	}},
	{Header: "LAST_ERROR", Value: func(s *meteringv1.CollectorSourceStatus) string { return s.GetLastError() }},
	{Header: "GAP_PERIODS", Value: func(s *meteringv1.CollectorSourceStatus) string { return fmt.Sprint(s.GetGapPeriods()) }},
}

// quantityText shows a missing quantity as "-" (no complete day), never 0.
func quantityText(q *string) string {
	if q == nil {
		return "-"
	}
	return *q
}

func int64Text(v *int64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprint(*v)
}

// parseGranularity maps "hour"/"day" to the enum. Unknown names are an error,
// so a typo never reads as an empty export.
func parseGranularity(name string) (meteringv1.Granularity, error) {
	switch name {
	case granularityHour:
		return meteringv1.Granularity_GRANULARITY_HOUR, nil
	case granularityDay:
		return meteringv1.Granularity_GRANULARITY_DAY, nil
	}
	return 0, fmt.Errorf("unknown granularity %q; valid granularities: %s, %s", name, granularityHour, granularityDay)
}

// NewCommand builds `minerva-operator metering ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "metering", Short: "Inspect usage across Organizations and Projects, export it, and check collectors"}
	root.AddCommand(
		newOrganizationUsageCommand(f),
		newUsageAcrossProjectsCommand(f),
		newExportCommand(f),
		newCollectorStatusCommand(f),
	)
	return root
}

func newOrganizationUsageCommand(f *opfactory.Factory) *cobra.Command {
	var organizationID, startText, endText string
	var meters []string
	var byProject bool
	cmd := &cobra.Command{
		Use:   "organization-usage",
		Short: "Show one Organization's usage totals over a window",
		Long: "Totals per meter (summed across services and clusters), or with --by-project the same totals per Project. " +
			"A quantity of - means no complete day in the window; a non-zero INCOMPLETE_HOURS means the total is low.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			start, err := cmdutil.ParseTimeFlag("--start", startText)
			if err != nil {
				return err
			}
			end, err := cmdutil.ParseTimeFlag("--end", endText)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			resp, err := client.MeteringPlatform.GetOrganizationUsage(cmd.Context(), organizationID, start, end, meters)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			if !byProject {
				return cmdutil.Print(cmd.OutOrStdout(), format, resp.GetTotals(), totalColumns)
			}
			return cmdutil.Print(cmd.OutOrStdout(), format, flattenProjects(resp.GetProjects()), projectTotalColumns)
		},
	}
	cmd.Flags().StringVar(&organizationID, "organization", "", "Organization to total (required)")
	cmd.Flags().StringVar(&startText, "start", "", "window start, inclusive: UTC date or RFC 3339 (required)")
	cmd.Flags().StringVar(&endText, "end", "", "window end, exclusive: UTC date or RFC 3339 (required)")
	cmd.Flags().StringSliceVar(&meters, "meter", nil, "meter to include (repeatable); default every meter")
	cmd.Flags().BoolVar(&byProject, "by-project", false, "show the per-Project breakdown instead of the Organization totals")
	cmd.MarkFlagRequired("organization")
	cmd.MarkFlagRequired("start")
	cmd.MarkFlagRequired("end")
	return cmd
}

// flattenProjects turns the nested per-Project totals into one row per meter.
func flattenProjects(projects []*meteringv1.ProjectUsage) []projectTotal {
	rows := make([]projectTotal, 0)
	for _, p := range projects {
		for _, m := range p.GetMeters() {
			rows = append(rows, projectTotal{projectID: p.GetProjectId(), total: m})
		}
	}
	return rows
}

func newUsageAcrossProjectsCommand(f *opfactory.Factory) *cobra.Command {
	var meter, startText, endText string
	var limit int
	cmd := &cobra.Command{
		Use:   "usage-across-projects",
		Short: "Rank every Project by its usage of one meter",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			start, err := cmdutil.ParseTimeFlag("--start", startText)
			if err != nil {
				return err
			}
			end, err := cmdutil.ParseTimeFlag("--end", endText)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.MeteringPlatform.ListUsageAcrossProjects(cmd.Context(), meter, start, end), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, acrossColumns)
		},
	}
	cmd.Flags().StringVar(&meter, "meter", "", "meter to rank by, as listed by the meters list (required)")
	cmd.Flags().StringVar(&startText, "start", "", "window start, inclusive: UTC date or RFC 3339 (required)")
	cmd.Flags().StringVar(&endText, "end", "", "window end, exclusive: UTC date or RFC 3339 (required)")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	cmd.MarkFlagRequired("meter")
	cmd.MarkFlagRequired("start")
	cmd.MarkFlagRequired("end")
	return cmd
}

func newExportCommand(f *opfactory.Factory) *cobra.Command {
	var startText, endText, granularityName, organizationID, projectID, reason string
	var limit int
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Export raw usage rows across every tenant (audited)",
		Long: "Writes the usage rows of every tenant over a window. Reads every tenant's data, so --reason is required and " +
			"is recorded in the audit log as metering.usage.export.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(reason) == "" {
				return fmt.Errorf("--reason must not be empty")
			}
			granularity, err := parseGranularity(granularityName)
			if err != nil {
				return err
			}
			start, err := cmdutil.ParseTimeFlag("--start", startText)
			if err != nil {
				return err
			}
			end, err := cmdutil.ParseTimeFlag("--end", endText)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.MeteringPlatform.ExportUsage(cmd.Context(), start, end, granularity, organizationID, projectID, reason), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, recordColumns)
		},
	}
	cmd.Flags().StringVar(&startText, "start", "", "window start, inclusive: UTC date or RFC 3339 (required)")
	cmd.Flags().StringVar(&endText, "end", "", "window end, exclusive: UTC date or RFC 3339 (required)")
	cmd.Flags().StringVar(&granularityName, "granularity", "", "hour or day (required); hour is kept for the last retention window only")
	cmd.Flags().StringVar(&organizationID, "organization", "", "only this Organization's rows")
	cmd.Flags().StringVar(&projectID, "project", "", "only this Project's rows")
	cmd.Flags().StringVar(&reason, "reason", "", "why the usage is exported; goes to the audit log (required)")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of rows (0 = unlimited)")
	cmd.MarkFlagRequired("start")
	cmd.MarkFlagRequired("end")
	cmd.MarkFlagRequired("granularity")
	cmd.MarkFlagRequired("reason")
	return cmd
}

func newCollectorStatusCommand(f *opfactory.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "collector-status",
		Short: "Show usage collection health per source over the last 7 days",
		Long:  "Use it to tell whether usage figures can be trusted: failing periods, lag and closed gaps per source.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			resp, err := client.MeteringPlatform.GetCollectorStatus(cmd.Context())
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, resp.GetSources(), collectorColumns)
		},
	}
}
