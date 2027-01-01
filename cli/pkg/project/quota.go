package project

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	paas "github.com/lon9/minerva/sdk/go"
)

// quotaRow is one count limit of a Project as `project quota` shows it.
type quotaRow struct {
	Service   string `json:"service"`
	Resource  string `json:"resource"`
	Used      int32  `json:"used"`
	Limit     int32  `json:"limit"`
	Remaining int32  `json:"remaining"`
}

var quotaColumns = []cmdutil.Column[quotaRow]{
	{Header: "SERVICE", Value: func(r quotaRow) string { return r.Service }},
	{Header: "RESOURCE", Value: func(r quotaRow) string { return r.Resource }},
	{Header: "USED", Value: func(r quotaRow) string { return strconv.Itoa(int(r.Used)) }},
	{Header: "LIMIT", Value: func(r quotaRow) string { return strconv.Itoa(int(r.Limit)) }},
	{Header: "REMAINING", Value: func(r quotaRow) string { return strconv.Itoa(int(r.Remaining)) }},
}

// limitSource is one service that reports the count limits it enforces.
type limitSource struct {
	service string
	fetch   func(ctx context.Context, c *paas.Client, projectID string) ([]*commonv1.ResourceLimit, error)
}

// limitSources lists the services that enforce per-Project count limits. Each
// answers for its own limits (IMP-48). The cluster-capacity reservations of
// Application, Function and Database are left out: a user cannot act on them.
var limitSources = []limitSource{
	{"pubsub", func(ctx context.Context, c *paas.Client, p string) ([]*commonv1.ResourceLimit, error) {
		return c.PubSub.GetLimits(ctx, p)
	}},
	{"routing", func(ctx context.Context, c *paas.Client, p string) ([]*commonv1.ResourceLimit, error) {
		return c.Routing.GetLimits(ctx, p)
	}},
	{"database", func(ctx context.Context, c *paas.Client, p string) ([]*commonv1.ResourceLimit, error) {
		return c.Database.GetLimits(ctx, p)
	}},
	{"storage", func(ctx context.Context, c *paas.Client, p string) ([]*commonv1.ResourceLimit, error) {
		return c.Storage.GetLimits(ctx, p)
	}},
}

// newQuotaCommand builds `minerva project quota`: the count limits of a
// Project and how much of each is left, gathered from the services.
func newQuotaCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "quota",
		Short: "Show a Project's count limits and how much of each is used",
		Long: "Shows the per-Project limits that make a create fail (custom domains, buckets, topics,\n" +
			"subscriptions, databases and their total storage in GB) with how much is used and how much\n" +
			"remains. A service that is not enabled for the Project, or cannot be reached, is reported on\n" +
			"stderr and left out.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			var rows []quotaRow
			failures := 0
			for _, src := range limitSources {
				limits, err := src.fetch(cmd.Context(), client, project)
				if err != nil {
					fmt.Fprintf(f.IOStreams.ErrOut, "%s: limits could not be read: %s\n", src.service,
						cmdutil.FriendlyError(err, cmdutil.Verbose(cmd)))
					failures++
					continue
				}
				for _, l := range limits {
					rows = append(rows, quotaRow{
						Service: src.service, Resource: l.GetResource(),
						Used: l.GetUsed(), Limit: l.GetLimit(), Remaining: max(l.GetLimit()-l.GetUsed(), 0),
					})
				}
			}
			if failures == len(limitSources) {
				// Each service's reason is already on stderr; repeating them here
				// printed every failure twice.
				return errors.New("no service could report limits for this Project (see the reasons above)")
			}
			return cmdutil.PrintOutput(cmd, rows, quotaColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}
