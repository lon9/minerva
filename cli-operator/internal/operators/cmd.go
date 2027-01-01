// Package operators implements `minerva-operator operators ...`
// (docs/design/operator-cli-sdk-design.md 6 章): WhoAmI/GrantOperator/
// RevokeOperator/ListOperators (ADR-0023).
package operators

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

var columns = []cmdutil.Column[string]{
	{Header: "USER_ID", Value: func(userID string) string { return userID }},
}

// NewCommand builds `minerva-operator operators ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "operators", Short: "Manage Platform Operators (ADR-0023)"}
	root.AddCommand(newWhoAmICommand(f), newGrantCommand(f), newRevokeCommand(f), newListCommand(f))
	return root
}

func newWhoAmICommand(f *opfactory.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show the caller's own User ID and whether they are a Platform Operator",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			resp, err := client.PlatformAdmin.WhoAmI(cmd.Context())
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}

			return cmdutil.PrintResult(cmd, resp, "user_id:     %s\nis_operator: %t\n", resp.GetUserId(), resp.GetIsOperator())
		},
	}
}

func newGrantCommand(f *opfactory.Factory) *cobra.Command {
	var user string
	cmd := &cobra.Command{
		Use:   "grant",
		Short: "Appoint a User as a Platform Operator",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.PlatformAdmin.GrantOperator(cmd.Context(), user); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &iamv1.GrantOperatorResponse{}, "Granted Operator to %q.\n", user)
		},
	}
	cmd.Flags().StringVar(&user, "user", "", "User ID to grant Operator status (required)")
	cmd.MarkFlagRequired("user")
	return cmd
}

func newRevokeCommand(f *opfactory.Factory) *cobra.Command {
	var user string
	var yes bool
	cmd := &cobra.Command{
		Use:   "revoke",
		Short: "Revoke a User's Platform Operator status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Revoke Operator status for %q?", user))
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

			if err := client.PlatformAdmin.RevokeOperator(cmd.Context(), user); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &iamv1.RevokeOperatorResponse{}, "Revoked Operator status for %q.\n", user)
		},
	}
	cmd.Flags().StringVar(&user, "user", "", "User ID to revoke Operator status from (required)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	cmd.MarkFlagRequired("user")
	return cmd
}

func newListCommand(f *opfactory.Factory) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List every registered Platform Operator's User ID",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.PlatformAdmin.ListOperators(cmd.Context()), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, columns)
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}
