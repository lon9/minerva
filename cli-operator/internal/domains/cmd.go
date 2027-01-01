// Package domains implements `minerva-operator domains ...`
// (routing-service-design.md 6 章): the Operator-side abuse handling for custom
// domains - list across every Project, force-release a domain, and manage the
// hostname blocklist.
package domains

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
)

var domainColumns = []cmdutil.Column[*routingv1.CustomDomain]{
	{Header: "ID", Value: func(d *routingv1.CustomDomain) string { return d.GetCustomDomainId() }},
	{Header: "PROJECT_ID", Value: func(d *routingv1.CustomDomain) string { return d.GetProjectId() }},
	{Header: "HOSTNAME", Value: func(d *routingv1.CustomDomain) string { return d.GetHostname() }},
	{Header: "TARGET", Value: func(d *routingv1.CustomDomain) string {
		if fn := d.GetFunctionId(); fn != "" {
			return fn
		}
		return d.GetApplicationId()
	}},
	{Header: "STATUS", Value: func(d *routingv1.CustomDomain) string { return cmdutil.StatusLabel(d.GetStatus()) }},
	{Header: "REASON", Value: func(d *routingv1.CustomDomain) string { return d.GetStatus().GetReason() }},
	{Header: "CREATED_AT", Value: func(d *routingv1.CustomDomain) string { return cmdutil.FormatTime(d.GetCreateTime()) }},
}

var blockedColumns = []cmdutil.Column[*routingv1.BlockedHostname]{
	{Header: "HOSTNAME", Value: func(b *routingv1.BlockedHostname) string { return b.GetHostname() }},
	{Header: "REASON", Value: func(b *routingv1.BlockedHostname) string { return b.GetReason() }},
	{Header: "CREATED_AT", Value: func(b *routingv1.BlockedHostname) string { return cmdutil.FormatTime(b.GetCreateTime()) }},
}

// validStates are the --state values the server accepts, in lifecycle order.
var validStates = []string{"PENDING_DNS", "PROVISIONING", "ACTIVE", "DNS_MISCONFIGURED", "FAILED", "EXPIRED", "RELEASED", "DELETING"}

// parseState normalises a --state value such as "active". "" is every live
// state. An unknown name is an error naming the valid ones, so a typo never
// reads as "no domains in that state".
func parseState(name string) (string, error) {
	if name == "" {
		return "", nil
	}
	upper := strings.ToUpper(name)
	if slices.Contains(validStates, upper) {
		return upper, nil
	}
	return "", fmt.Errorf("unknown state %q; valid states: %s", name, strings.Join(validStates, ", "))
}

// NewCommand builds `minerva-operator domains ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "domains", Short: "Handle custom domain abuse across every Project (list, force-release, blocklist)"}
	root.AddCommand(newListCommand(f), newForceReleaseCommand(f), newBlocklistCommand(f))
	return root
}

func newListCommand(f *opfactory.Factory) *cobra.Command {
	var hostname, project, state string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List live custom domains across every Project",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := parseState(state)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.RoutingPlatform.ListAllCustomDomains(cmd.Context(), hostname, project, st), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, domainColumns)
		},
	}
	cmd.Flags().StringVar(&hostname, "hostname", "", "only the domain with exactly this hostname")
	cmd.Flags().StringVar(&project, "project", "", "only this Project's domains")
	cmd.Flags().StringVar(&state, "state", "", "only domains in this state (e.g. active, pending_dns); default: every live state")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newForceReleaseCommand(f *opfactory.Factory) *cobra.Command {
	var domainID, reason string
	var yes bool
	cmd := &cobra.Command{
		Use:   "force-release",
		Short: "Stop serving a custom domain and release its hostname",
		Long: "Deletes the domain's routing resources and moves it to RELEASED. The reason is recorded in the audit " +
			"log; the owning Project is notified that the domain was released, without the reason. Idempotent. " +
			"Releasing does not stop the owner claiming the hostname again: add it to the blocklist as well when " +
			"that is the intent.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(reason) == "" {
				return fmt.Errorf("--reason must not be empty")
			}
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Force-release custom domain %q?", domainID))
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

			d, err := client.RoutingPlatform.ForceReleaseCustomDomain(cmd.Context(), domainID, reason)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, d, "Released %q (%s), now %s.\n", d.GetHostname(), d.GetCustomDomainId(), d.GetStatus().GetReason())
		},
	}
	cmd.Flags().StringVar(&domainID, "domain", "", "custom domain ID (required)")
	cmd.Flags().StringVar(&reason, "reason", "", "why the domain is released; goes to the audit log (required)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	cmd.MarkFlagRequired("domain")
	cmd.MarkFlagRequired("reason")
	return cmd
}

func newBlocklistCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "blocklist", Short: "Manage hostnames that cannot be claimed as custom domains"}
	root.AddCommand(newBlocklistAddCommand(f), newBlocklistRemoveCommand(f), newBlocklistListCommand(f))
	return root
}

func newBlocklistAddCommand(f *opfactory.Factory) *cobra.Command {
	var hostname, reason string
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Block a hostname (exact match) from being claimed",
		Long:  "Idempotent. Domains that already hold the hostname are not released; use force-release for those.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			b, err := client.RoutingPlatform.BlockHostname(cmd.Context(), hostname, reason)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, b, "Blocked %q.\n", b.GetHostname())
		},
	}
	cmd.Flags().StringVar(&hostname, "hostname", "", "hostname to block (required)")
	cmd.Flags().StringVar(&reason, "reason", "", "why the hostname is blocked (required)")
	cmd.MarkFlagRequired("hostname")
	cmd.MarkFlagRequired("reason")
	return cmd
}

func newBlocklistRemoveCommand(f *opfactory.Factory) *cobra.Command {
	var hostname string
	var yes bool
	cmd := &cobra.Command{
		Use:   "remove",
		Short: "Lift the block on a hostname",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Unblock hostname %q?", hostname))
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

			if err := client.RoutingPlatform.UnblockHostname(cmd.Context(), hostname); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &routingv1.UnblockHostnameResponse{}, "Unblocked %q.\n", hostname)
		},
	}
	cmd.Flags().StringVar(&hostname, "hostname", "", "hostname to unblock (required)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	cmd.MarkFlagRequired("hostname")
	return cmd
}

func newBlocklistListCommand(f *opfactory.Factory) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List blocked hostnames",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.RoutingPlatform.ListBlockedHostnames(cmd.Context()), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, blockedColumns)
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}
