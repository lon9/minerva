package iam

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

var roleTypeNames = map[iamv1.RoleType]string{
	iamv1.RoleType_ROLE_TYPE_BASIC:      "basic",
	iamv1.RoleType_ROLE_TYPE_PREDEFINED: "predefined",
	iamv1.RoleType_ROLE_TYPE_CUSTOM:     "custom",
}

func formatRoleType(rt iamv1.RoleType) string {
	if name, ok := roleTypeNames[rt]; ok {
		return name
	}
	return rt.String()
}

var roleColumns = []cmdutil.Column[*iamv1.Role]{
	{Header: "ID", Value: func(r *iamv1.Role) string { return r.RoleId }},
	{Header: "TYPE", Value: func(r *iamv1.Role) string { return formatRoleType(r.Type) }},
	{Header: "PROJECT", Value: func(r *iamv1.Role) string { return r.ProjectId }},
	{Header: "NAME", Value: func(r *iamv1.Role) string { return r.Name }},
	{Header: "PERMISSIONS", Value: func(r *iamv1.Role) string { return strings.Join(r.PermissionKeys, ",") }},
	{Header: "CREATED_AT", Value: func(r *iamv1.Role) string { return cmdutil.FormatTime(r.CreateTime) }},
}

// newRolesCommand builds `minerva iam roles ...` (implementation todo Phase
// 5). Only custom roles are writable (basic/predefined roles are read-only
// per iam_admin.proto's comment on CreateCustomRole - design doc 6.1 章).
func newRolesCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{Use: "roles", Short: "Manage IAM Roles (custom roles only are writable)"}
	root.AddCommand(
		newRolesCreateCommand(f),
		newRolesUpdateCommand(f),
		newRolesDeleteCommand(f),
		newRolesGetCommand(f),
		newRolesListCommand(f),
	)
	return root
}

func newRolesCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, name string
	var permissions []string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a custom Role",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			role, err := client.IAM.CreateCustomRole(cmd.Context(), project, name, permissions)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, role, "Created role %q (id %s).\n", role.Name, role.RoleId)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&name, "name", "", "Role name (required)")
	cmd.Flags().StringArrayVar(&permissions, "permission", nil, "permission_key to grant (repeatable)")
	cmd.MarkFlagRequired("name")
	return cmd
}

func newRolesUpdateCommand(f *cmdutil.Factory) *cobra.Command {
	var name string
	var permissions []string
	cmd := &cobra.Command{
		Use:   "update <role-id>",
		Short: "Replace a custom Role's name and permissions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			var role *iamv1.Role
			err = cmdutil.RetryOnStale(cmd.Context(), func() error {
				current, err := client.IAM.GetRole(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				role, err = client.IAM.UpdateCustomRole(cmd.Context(), args[0], name, permissions, current.GetEtag())
				return err
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, role, "Updated role %q.\n", role.RoleId)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "new Role name (required)")
	cmd.Flags().StringArrayVar(&permissions, "permission", nil, "permission_key to grant (repeatable); replaces the existing set")
	cmd.MarkFlagRequired("name")
	return cmd
}

func newRolesDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <role-id>",
		Short: "Delete a custom Role",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Delete role %q?", args[0]))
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

			if err := client.IAM.DeleteCustomRole(cmd.Context(), args[0]); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &iamv1.DeleteCustomRoleResponse{}, "Deleted role %q.\n", args[0])
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

func newRolesGetCommand(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "get <role-id>",
		Short: "Get a Role",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			role, err := client.IAM.GetRole(cmd.Context(), args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, role, roleColumns)
		},
	}
}

func newRolesListCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Roles (global basic/predefined roles, plus --project's custom roles)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.IAM.ListRoles(cmd.Context(), project), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, roleColumns)
		},
	}
	cmdutil.AddOptionalProjectFlag(cmd, f, &project, "also include this Project's custom roles (omit for global roles only)")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}
