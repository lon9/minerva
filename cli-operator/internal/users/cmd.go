// Package users implements `minerva-operator users ...`: looking up every User
// on the platform regardless of Organization (IamPlatformAdminService.ListAllUsers).
// The tenant `minerva iam users` only sees the caller's own Organization.
package users

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

var columns = []cmdutil.Column[*iamv1.User]{
	{Header: "ID", Value: func(u *iamv1.User) string { return u.GetUserId() }},
	{Header: "EMAIL", Value: func(u *iamv1.User) string { return u.GetEmail() }},
	{Header: "STATUS", Value: func(u *iamv1.User) string {
		if u.GetDeactivateTime() != nil {
			return "deactivated"
		}
		return "active"
	}},
	{Header: "CREATED_AT", Value: func(u *iamv1.User) string { return cmdutil.FormatTime(u.GetCreateTime()) }},
}

// NewCommand builds `minerva-operator users ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "users", Short: "Look up users across every Organization (Operator only)"}
	root.AddCommand(newListCommand(f), newDeactivateCommand(f), newReactivateCommand(f))
	return root
}

func newListCommand(f *opfactory.Factory) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List every user on the platform, including their email addresses",
		Long: "List every user on the platform regardless of Organization, with id and email. Use it to find a\n" +
			"user id, for example before 'operators grant'. The output contains personal data (email addresses).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.PlatformAdmin.ListAllUsers(cmd.Context()), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, columns)
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newDeactivateCommand(f *opfactory.Factory) *cobra.Command {
	var user string
	var yes bool
	cmd := &cobra.Command{
		Use:   "deactivate",
		Short: "Deactivate a user: no login, no refresh, every authorization check denies them",
		Long: "Deactivate a user, for example when they leave or their account is compromised (ADR-0139).\n" +
			"They cannot log in or refresh, IAM authorization denies them, and their sessions and refresh tokens are\n" +
			"revoked. Access tokens already issued keep working on paths that do not ask IAM for at most 10 minutes.\n" +
			"You cannot deactivate yourself. Undo it with 'users reactivate'.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Deactivate user %q?", user))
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
			if err := client.PlatformAdmin.DeactivateUser(cmd.Context(), user); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &iamv1.DeactivateUserResponse{}, "Deactivated user %q. Access tokens already issued last up to 10 minutes.\n", user)
		},
	}
	cmd.Flags().StringVar(&user, "user", "", "User ID to deactivate (required; find it with 'users list')")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	cmd.MarkFlagRequired("user")
	return cmd
}

func newReactivateCommand(f *opfactory.Factory) *cobra.Command {
	var user string
	cmd := &cobra.Command{
		Use:   "reactivate",
		Short: "Let a deactivated user log in again",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()
			if err := client.PlatformAdmin.ReactivateUser(cmd.Context(), user); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &iamv1.ReactivateUserResponse{}, "Reactivated user %q. They need to log in again.\n", user)
		},
	}
	cmd.Flags().StringVar(&user, "user", "", "User ID to reactivate (required)")
	cmd.MarkFlagRequired("user")
	return cmd
}
