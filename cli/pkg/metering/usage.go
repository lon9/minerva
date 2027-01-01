package metering

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
	sdkmetering "github.com/lon9/minerva/sdk/go/metering"
)

const (
	// defaultSince is the range `usage get` reads when --since is not given.
	defaultSince = 7 * 24 * time.Hour
	day          = 24 * time.Hour

	missingQuantity = "missing"
	emptyUsageNote  = "note: no usage rows. Usage is aggregated after each period closes, so a new Project or the current hour has none yet."
	allocationNote  = "note: quantities integrate what was allocated (CPU/memory requests, provisioned storage), not what was actually used."
)

var granularities = map[string]meteringv1.Granularity{
	"hour":  meteringv1.Granularity_GRANULARITY_HOUR,
	"day":   meteringv1.Granularity_GRANULARITY_DAY,
	"month": meteringv1.Granularity_GRANULARITY_MONTH,
}

var groupBys = map[string]meteringv1.GroupBy{
	"none":    meteringv1.GroupBy_GROUP_BY_NONE,
	"service": meteringv1.GroupBy_GROUP_BY_SERVICE,
}

// usageRow is one point of one series. Quantity stays the server's base-unit
// decimal string (nil when the period has no complete data, which is not 0);
// Display is the converted form for people.
type usageRow struct {
	StartTime string  `json:"startTime" yaml:"startTime"`
	Meter     string  `json:"meter" yaml:"meter"`
	Service   string  `json:"service,omitempty" yaml:"service,omitempty"`
	Unit      string  `json:"unit" yaml:"unit"`
	Quantity  *string `json:"quantity" yaml:"quantity"`
	Display   string  `json:"display,omitempty" yaml:"display,omitempty"`
	Complete  bool    `json:"complete" yaml:"complete"`
}

func flatten(series []*meteringv1.UsageSeries) []usageRow {
	var rows []usageRow
	for _, s := range series {
		for _, p := range s.Points {
			row := usageRow{
				StartTime: cmdutil.FormatTime(p.StartTime),
				Meter:     s.Meter,
				Service:   s.Service,
				Unit:      s.Unit,
				Quantity:  p.Quantity,
				Complete:  p.Complete,
			}
			if p.Quantity != nil {
				row.Display = display(s.Unit, *p.Quantity)
			}
			rows = append(rows, row)
		}
	}
	return rows
}

func usageColumns(grouped bool) []cmdutil.Column[usageRow] {
	cols := []cmdutil.Column[usageRow]{
		{Header: "PERIOD", Value: func(r usageRow) string { return r.StartTime }},
		{Header: "METER", Value: func(r usageRow) string { return r.Meter }},
	}
	if grouped {
		cols = append(cols, cmdutil.Column[usageRow]{Header: "SERVICE", Value: func(r usageRow) string { return r.Service }})
	}
	return append(cols,
		cmdutil.Column[usageRow]{Header: "QUANTITY", Value: func(r usageRow) string {
			if r.Quantity == nil {
				return missingQuantity
			}
			return quantityCell(*r.Quantity)
		}},
		cmdutil.Column[usageRow]{Header: "UNIT", Value: func(r usageRow) string { return r.Unit }},
		cmdutil.Column[usageRow]{Header: "DISPLAY", Value: func(r usageRow) string { return r.Display }},
		cmdutil.Column[usageRow]{Header: "COMPLETE", Value: func(r usageRow) string { return strconv.FormatBool(r.Complete) }},
	)
}

// quantityCell drops floating-point noise from a table quantity. -o json/yaml
// keep the server's value untouched.
func quantityCell(q string) string {
	if !strings.Contains(q, ".") {
		return q // integers are exact; float64 would lose digits on large ones
	}
	v, err := strconv.ParseFloat(q, 64)
	if err != nil {
		return q
	}
	return cmdutil.RoundQuantity(v)
}

func newGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project, organization, granularity, groupBy string
	var since time.Duration
	var meters, services []string
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Print the metered usage of a Project",
		Long: "Print the metered usage of a Project as one row per period, meter (and service with --group-by service).\n" +
			"QUANTITY is the base unit the server stores; DISPLAY is the same value converted for reading.\n" +
			"Quantities integrate what was allocated, not what was actually used. A period that is not complete is\n" +
			"missing data for part of it, and a period without any complete data shows no quantity (not 0).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			g, ok := granularities[granularity]
			if !ok {
				return fmt.Errorf("--granularity must be one of hour, day, month")
			}
			by, ok := groupBys[groupBy]
			if !ok {
				return fmt.Errorf("--group-by must be one of none, service")
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			end := time.Now()
			query := sdkmetering.UsageQuery{
				ProjectID:   project,
				Start:       end.Add(-since),
				End:         end,
				Granularity: g,
				Meters:      meters,
				GroupBy:     by,
				Services:    services,
			}
			var resp *meteringv1.GetProjectUsageResponse
			if organization != "" {
				resp, err = client.Metering.GetOrganizationProjectUsage(cmd.Context(), organization, query)
			} else {
				resp, err = client.Metering.GetProjectUsage(cmd.Context(), query)
			}
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			rows := flatten(resp.Series)
			if err := cmdutil.Print(cmd.OutOrStdout(), format, rows, usageColumns(by == meteringv1.GroupBy_GROUP_BY_SERVICE)); err != nil {
				return err
			}
			if format == cmdutil.FormatTable {
				if len(rows) == 0 {
					fmt.Fprintln(cmd.OutOrStdout(), emptyUsageNote)
				}
				printNotes(cmd, resp.IncompletePeriods)
			}
			return nil
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&organization, "organization", "", "read as an owner of this Organization, which also works for a deleted Project (give its id with --project)")
	cmdutil.SinceVar(cmd.Flags(), &since, defaultSince, "how far back to read, e.g. 36h or 7d (hour granularity: at most 7d, day: 400d, month: 732d)")
	cmd.Flags().StringVar(&granularity, "granularity", "day", "period of one row: hour, day or month (UTC)")
	cmd.Flags().StringVar(&groupBy, "group-by", "none", "none sums the services; service splits each meter by the service that produced it")
	cmd.Flags().StringSliceVar(&meters, "meter", nil, "only these meters (see 'usage meters'); repeatable")
	cmd.Flags().StringSliceVar(&services, "service", nil, "only these services; repeatable")
	return cmd
}

func printNotes(cmd *cobra.Command, incomplete int32) {
	out := cmd.OutOrStdout()
	fmt.Fprintln(out)
	fmt.Fprintln(out, allocationNote)
	if incomplete > 0 {
		fmt.Fprintf(out, "note: %d period(s) are missing data for part of their time; their quantity covers only the complete part.\n", incomplete)
	}
}

var meterColumns = []cmdutil.Column[*meteringv1.Meter]{
	{Header: "NAME", Value: func(m *meteringv1.Meter) string { return m.Name }},
	{Header: "UNIT", Value: func(m *meteringv1.Meter) string { return m.Unit }},
	{Header: "SERVICE", Value: func(m *meteringv1.Meter) string { return m.Service }},
}

func newMetersCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "meters",
		Short: "List the meters usage is recorded for",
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

			meters, err := client.Metering.ListMeters(cmd.Context(), project)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.Print(cmd.OutOrStdout(), format, meters, meterColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}
