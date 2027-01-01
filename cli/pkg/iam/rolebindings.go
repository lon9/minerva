package iam

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

var roleBindingColumns = []cmdutil.Column[*iamv1.RoleBinding]{
	{Header: "ID", Value: func(rb *iamv1.RoleBinding) string { return rb.RoleBindingId }},
	{Header: "PROJECT", Value: func(rb *iamv1.RoleBinding) string { return rb.ProjectId }},
	{Header: "PRINCIPAL_TYPE", Value: func(rb *iamv1.RoleBinding) string { return formatPrincipalType(rb.Principal.GetPrincipalType()) }},
	{Header: "PRINCIPAL_ID", Value: func(rb *iamv1.RoleBinding) string { return rb.Principal.GetPrincipalId() }},
	{Header: "ROLE", Value: func(rb *iamv1.RoleBinding) string { return rb.RoleId }},
	{Header: "CREATED_AT", Value: func(rb *iamv1.RoleBinding) string { return cmdutil.FormatTime(rb.CreateTime) }},
}

// newRoleBindingsCommand builds `minerva iam role-bindings ...`
// (implementation todo Phase 5).
func newRoleBindingsCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{Use: "role-bindings", Short: "Manage IAM RoleBindings"}
	root.AddCommand(
		newRoleBindingsCreateCommand(f),
		newRoleBindingsDeleteCommand(f),
		newRoleBindingsListCommand(f),
	)
	return root
}

func newRoleBindingsCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, role string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Bind a principal to a Role, scoped to a Project",
		Args:  cobra.NoArgs,
	}
	principalType, principalID := principalFlags(cmd)
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&role, "role", "", "Role ID to bind (required)")
	cmd.MarkFlagRequired("role")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		principal, err := parsePrincipal(*principalType, *principalID)
		if err != nil {
			return err
		}
		client, err := f.Client(cmd.Context())
		if err != nil {
			return err
		}
		defer client.Close()

		rb, err := client.IAM.CreateRoleBinding(cmd.Context(), project, principal, role)
		if err != nil {
			return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
		}
		return cmdutil.PrintResult(cmd, rb, "Created role binding %q.\n", rb.RoleBindingId)
	}
	return cmd
}

func newRoleBindingsDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a RoleBinding",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Delete role binding %q?", args[0]))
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

			if err := client.IAM.DeleteRoleBinding(cmd.Context(), args[0]); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &iamv1.DeleteRoleBindingResponse{}, "Deleted role binding %q.\n", args[0])
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

func newRoleBindingsListCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List RoleBindings scoped to a Project",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.IAM.ListRoleBindings(cmd.Context(), project), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, roleBindingColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}
