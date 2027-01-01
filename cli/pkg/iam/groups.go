package iam

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

var groupColumns = []cmdutil.Column[*iamv1.Group]{
	{Header: "ID", Value: func(g *iamv1.Group) string { return g.GroupId }},
	{Header: "PROJECT", Value: func(g *iamv1.Group) string { return g.ProjectId }},
	{Header: "NAME", Value: func(g *iamv1.Group) string { return g.Name }},
	{Header: "CREATED_AT", Value: func(g *iamv1.Group) string { return cmdutil.FormatTime(g.CreateTime) }},
}

var principalColumns = []cmdutil.Column[*iamv1.Principal]{
	{Header: "TYPE", Value: func(p *iamv1.Principal) string { return formatPrincipalType(p.PrincipalType) }},
	{Header: "ID", Value: func(p *iamv1.Principal) string { return p.PrincipalId }},
}

// newGroupsCommand builds `minerva iam groups ...` (implementation todo
// Phase 5).
func newGroupsCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{Use: "groups", Short: "Manage IAM Groups"}
	root.AddCommand(
		newGroupsCreateCommand(f),
		newGroupsGetCommand(f),
		newGroupsListCommand(f),
		newGroupsDeleteCommand(f),
		newGroupsAddMemberCommand(f),
		newGroupsRemoveMemberCommand(f),
		newGroupsListMembersCommand(f),
	)
	return root
}

func newGroupsCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, name string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a Group",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			group, err := client.IAM.CreateGroup(cmd.Context(), project, name)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, group, "Created group %q (id %s).\n", group.Name, group.GroupId)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&name, "name", "", "Group name (required)")
	cmd.MarkFlagRequired("name")
	return cmd
}

func newGroupsGetCommand(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "Get a Group",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			group, err := client.IAM.GetGroup(cmd.Context(), args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, group, groupColumns)
		},
	}
}

func newGroupsListCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Groups",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.IAM.ListGroups(cmd.Context(), project), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, groupColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newGroupsDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a Group",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Delete group %q?", args[0]))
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

			if err := client.IAM.DeleteGroup(cmd.Context(), args[0]); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &iamv1.DeleteGroupResponse{}, "Deleted group %q.\n", args[0])
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

func principalFlags(cmd *cobra.Command) (principalType, principalID *string) {
	principalType = cmd.Flags().String("principal-type", "", "member's principal type: user, service_account, or group (required)")
	principalID = cmd.Flags().String("principal-id", "", "member's principal id (required)")
	cmd.MarkFlagRequired("principal-type")
	cmd.MarkFlagRequired("principal-id")
	return principalType, principalID
}

func newGroupsAddMemberCommand(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add-member <group-id>",
		Short: "Add a member (User, ServiceAccount, or Group) to a Group",
		Args:  cobra.ExactArgs(1),
	}
	principalType, principalID := principalFlags(cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		member, err := parsePrincipal(*principalType, *principalID)
		if err != nil {
			return err
		}
		client, err := f.Client(cmd.Context())
		if err != nil {
			return err
		}
		defer client.Close()

		if err := client.IAM.AddGroupMember(cmd.Context(), args[0], member); err != nil {
			return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
		}
		return cmdutil.PrintResult(cmd, &iamv1.AddGroupMemberResponse{}, "Added %s %s to group %q.\n", *principalType, *principalID, args[0])
	}
	return cmd
}

func newGroupsRemoveMemberCommand(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "remove-member <group-id>",
		Short: "Remove a member from a Group",
		Args:  cobra.ExactArgs(1),
	}
	principalType, principalID := principalFlags(cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		member, err := parsePrincipal(*principalType, *principalID)
		if err != nil {
			return err
		}
		client, err := f.Client(cmd.Context())
		if err != nil {
			return err
		}
		defer client.Close()

		if err := client.IAM.RemoveGroupMember(cmd.Context(), args[0], member); err != nil {
			return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
		}
		return cmdutil.PrintResult(cmd, &iamv1.RemoveGroupMemberResponse{}, "Removed %s %s from group %q.\n", *principalType, *principalID, args[0])
	}
	return cmd
}

func newGroupsListMembersCommand(f *cmdutil.Factory) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "list-members <group-id>",
		Short: "List a Group's members",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.IAM.ListGroupMembers(cmd.Context(), args[0]), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, principalColumns)
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}
