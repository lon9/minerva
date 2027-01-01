package pubsub

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

var usageColumns = []cmdutil.Column[*pubsubv1.GetUsageResponse]{
	{Header: "RETAINED_BYTES", Value: func(u *pubsubv1.GetUsageResponse) string { return fmt.Sprint(u.RetainedBytes) }},
	{Header: "RETAINED_MESSAGES", Value: func(u *pubsubv1.GetUsageResponse) string { return fmt.Sprint(u.RetainedMessages) }},
	{Header: "CONNECTIONS", Value: func(u *pubsubv1.GetUsageResponse) string { return fmt.Sprint(u.Connections) }},
	{Header: "SAMPLED", Value: func(u *pubsubv1.GetUsageResponse) string { return cmdutil.FormatTime(u.SampleTime) }},
}

func newUsageCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "usage",
		Short: "Show the Project's retained messages and open connections",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			usage, err := client.PubSub.GetUsage(cmd.Context(), project)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, usage, usageColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}
