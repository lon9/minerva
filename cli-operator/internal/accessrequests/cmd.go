// Package accessrequests implements `minerva-operator access-requests ...`
// (ADR-0023): an Operator submits, withdraws, and reviews the platform-wide
// queue of Project access requests. Approving or rejecting a request is done
// with the tenant `minerva iam access-requests approve|reject` command, because
// that decision belongs to the target Project's administrators.
package accessrequests

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

var columns = []cmdutil.Column[*iamv1.AccessRequest]{
	{Header: "ID", Value: func(r *iamv1.AccessRequest) string { return r.GetAccessRequestId() }},
	{Header: "PROJECT_ID", Value: func(r *iamv1.AccessRequest) string { return r.GetProjectId() }},
	{Header: "REQUESTER", Value: func(r *iamv1.AccessRequest) string { return r.GetRequester().GetPrincipalId() }},
	{Header: "REQUESTED_ROLE_ID", Value: func(r *iamv1.AccessRequest) string { return r.GetRequestedRoleId() }},
	{Header: "STATUS", Value: func(r *iamv1.AccessRequest) string {
		return strings.TrimPrefix(r.GetStatus().String(), "ACCESS_REQUEST_STATUS_")
	}},
	{Header: "CREATED_AT", Value: func(r *iamv1.AccessRequest) string { return cmdutil.FormatTime(r.GetCreateTime()) }},
}

// NewCommand builds `minerva-operator access-requests ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "access-requests", Short: "Submit, withdraw, and review the platform-wide Project access request queue (ADR-0023)"}
	root.AddCommand(newCreateCommand(f), newWithdrawCommand(f), newListCommand(f))
	return root
}

func newCreateCommand(f *opfactory.Factory) *cobra.Command {
	var projectID, roleID, reason string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Submit an access request for a role on a Project as the calling Operator",
		Long: "Submit an access request as the calling Operator. The requester is always you. The request stays\n" +
			"pending until a Project administrator approves or rejects it, and approval alone creates the role binding.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			req, err := client.PlatformAdmin.CreateAccessRequest(cmd.Context(), projectID, roleID, reason)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, req, "Submitted access request %s (status %s).\n", req.GetAccessRequestId(), strings.TrimPrefix(req.GetStatus().String(), "ACCESS_REQUEST_STATUS_"))
		},
	}
	cmd.Flags().StringVar(&projectID, "project", "", "Project ID the role applies to (required)")
	cmd.Flags().StringVar(&roleID, "role", "", "requested role ID (required)")
	cmd.Flags().StringVar(&reason, "reason", "", "why the access is needed")
	cmd.MarkFlagRequired("project")
	cmd.MarkFlagRequired("role")
	return cmd
}

func newWithdrawCommand(f *opfactory.Factory) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "withdraw <access_request_id>",
		Short: "Withdraw one of your own still-pending access requests",
		Long: "Withdraw an access request you submitted that is still pending. It is never approved, and a withdrawn\n" +
			"request cannot be reopened; submit a new one with 'create' if needed.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			id := args[0]
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Withdraw access request %q?", id))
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

			withdrawn, err := client.PlatformAdmin.WithdrawAccessRequest(cmd.Context(), id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, withdrawn, "Withdrew access request %s.\n", id)
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

func newListCommand(f *opfactory.Factory) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List access requests across every Project (the Operator-wide queue)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.PlatformAdmin.ListAccessRequests(cmd.Context()), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, columns)
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}
