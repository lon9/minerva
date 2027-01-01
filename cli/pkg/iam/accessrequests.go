package iam

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	paas "github.com/lon9/minerva/sdk/go"
)

var permissionColumns = []cmdutil.Column[*iamv1.Permission]{
	{Header: "SERVICE", Value: func(p *iamv1.Permission) string { return p.Service }},
	{Header: "PERMISSION", Value: func(p *iamv1.Permission) string { return p.PermissionKey }},
}

func formatAccessRequestStatus(s iamv1.AccessRequestStatus) string {
	return strings.ToLower(strings.TrimPrefix(s.String(), "ACCESS_REQUEST_STATUS_"))
}

var accessRequestColumns = []cmdutil.Column[*iamv1.AccessRequest]{
	{Header: "ID", Value: func(a *iamv1.AccessRequest) string { return a.AccessRequestId }},
	{Header: "PROJECT", Value: func(a *iamv1.AccessRequest) string { return a.ProjectId }},
	{Header: "REQUESTER", Value: func(a *iamv1.AccessRequest) string { return a.Requester.GetPrincipalId() }},
	{Header: "ROLE", Value: func(a *iamv1.AccessRequest) string { return a.RequestedRoleId }},
	{Header: "STATUS", Value: func(a *iamv1.AccessRequest) string { return formatAccessRequestStatus(a.Status) }},
	{Header: "REASON", Value: func(a *iamv1.AccessRequest) string { return a.Reason }},
	{Header: "DECIDED_BY", Value: func(a *iamv1.AccessRequest) string { return a.DecidedBy }},
	{Header: "CREATED_AT", Value: func(a *iamv1.AccessRequest) string { return cmdutil.FormatTime(a.CreateTime) }},
}

// newPermissionsCommand builds `minerva iam permissions ...`.
func newPermissionsCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{Use: "permissions", Short: "Browse the registered permission catalog"}
	root.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List every registered permission",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := client.IAM.ListPermissions(cmd.Context())
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, permissionColumns)
		},
	})
	return root
}

// newAccessRequestsCommand builds `minerva iam access-requests ...`: the
// Project admin's side of an Operator's access request (iam-service-design.md
// 10.5 章). Operators create requests with minerva-operator.
func newAccessRequestsCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{Use: "access-requests", Short: "Review Operator access requests for a Project"}
	root.AddCommand(
		newAccessRequestsListCommand(f),
		newAccessRequestsDecideCommand(f, "approve", "Approve", "Approved", func(c *paas.Client, cmd *cobra.Command, id string) (*iamv1.AccessRequest, error) {
			return c.IAM.ApproveAccessRequest(cmd.Context(), id)
		}),
		newAccessRequestsDecideCommand(f, "reject", "Reject", "Rejected", func(c *paas.Client, cmd *cobra.Command, id string) (*iamv1.AccessRequest, error) {
			return c.IAM.RejectAccessRequest(cmd.Context(), id)
		}),
	)
	return root
}

func newAccessRequestsListCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List access requests for a Project",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.IAM.ListAccessRequests(cmd.Context(), project), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, accessRequestColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

// newAccessRequestsDecideCommand builds approve/reject, which differ only in
// the RPC they call. Both change who can touch the Project, so both confirm.
func newAccessRequestsDecideCommand(f *cmdutil.Factory, verb, title, past string, decide func(*paas.Client, *cobra.Command, string) (*iamv1.AccessRequest, error)) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   verb + " <access-request-id>",
		Short: title + " an access request",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("%s access request %q?", title, args[0]))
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

			decided, err := decide(client, cmd, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, decided, "%s access request %q.\n", past, args[0])
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}
