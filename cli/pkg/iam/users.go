package iam

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

var userColumns = []cmdutil.Column[*iamv1.User]{
	{Header: "ID", Value: func(u *iamv1.User) string { return u.UserId }},
	{Header: "EMAIL", Value: func(u *iamv1.User) string { return u.Email }},
	{Header: "CREATED_AT", Value: func(u *iamv1.User) string { return cmdutil.FormatTime(u.CreateTime) }},
}

// newUsersCommand builds `minerva iam users ...` (implementation todo Phase
// 5). Users themselves are never created via this CLI (they come from the
// OAuth2 login provider, iam-service-design.md); only list is exposed, and only
// for the members of one Organization (a user in another Organization cannot be
// looked up).
func newUsersCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{Use: "users", Short: "View IAM Users"}
	root.AddCommand(newUsersListCommand(f))
	return root
}

func newUsersListCommand(f *cmdutil.Factory) *cobra.Command {
	var limit int
	var organizationID string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the Users who are members of an Organization",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.IAM.ListUsers(cmd.Context(), organizationID), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, userColumns)
		},
	}
	cmd.Flags().StringVar(&organizationID, "organization", "", "Organization ID (required)")
	cmd.MarkFlagRequired("organization")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

// newWhoamiCommand builds `minerva iam whoami` (implementation todo Phase
// 5), a sibling of `users` rather than a `users` subcommand per the todo
// list's own naming ("minerva iam users {get,list} / minerva iam whoami").
func newWhoamiCommand(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Print the caller's own User (GetCurrentUser)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			user, err := client.IAM.GetCurrentUser(cmd.Context())
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, user, userColumns)
		},
	}
}
