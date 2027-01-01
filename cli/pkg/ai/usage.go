package ai

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
)

type usageRow struct {
	Date         string `json:"date" yaml:"date"`
	Feature      string `json:"feature" yaml:"feature"`
	InputTokens  int64  `json:"inputTokens" yaml:"inputTokens"`
	OutputTokens int64  `json:"outputTokens" yaml:"outputTokens"`
	Requests     int64  `json:"requests" yaml:"requests"`
}

var usageColumns = []cmdutil.Column[usageRow]{
	{Header: "DATE", Value: func(r usageRow) string { return r.Date }},
	{Header: "FEATURE", Value: func(r usageRow) string { return r.Feature }},
	{Header: "INPUT TOKENS", Value: func(r usageRow) string { return fmt.Sprint(r.InputTokens) }},
	{Header: "OUTPUT TOKENS", Value: func(r usageRow) string { return fmt.Sprint(r.OutputTokens) }},
	{Header: "REQUESTS", Value: func(r usageRow) string { return fmt.Sprint(r.Requests) }},
}

func usageRows(days []*aiv1.AiUsageDay) []usageRow {
	rows := make([]usageRow, 0, len(days))
	for _, d := range days {
		rows = append(rows, usageRow{
			Date: d.GetDayStartTime().AsTime().UTC().Format("2006-01-02"), Feature: d.GetFeature(),
			InputTokens: d.GetInputTokens(), OutputTokens: d.GetOutputTokens(), Requests: d.GetRequests(),
		})
	}
	return rows
}

func newUsageCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var days int32
	cmd := &cobra.Command{
		Use:   "usage",
		Short: "Show a Project's AI token usage per day and feature (UTC)",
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

			resp, err := client.AI.GetUsage(cmd.Context(), project, days)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.Print(cmd.OutOrStdout(), format, usageRows(resp.GetDays()), usageColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().Int32Var(&days, "days", 0, "Number of recent days to include, today included (default 30, max 90)")
	return cmd
}
