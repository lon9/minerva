package organization

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
)

var memberColumns = []cmdutil.Column[*organizationv1.OrganizationMember]{
	{Header: "ORGANIZATION_ID", Value: func(m *organizationv1.OrganizationMember) string { return m.OrganizationId }},
	{Header: "PRINCIPAL_ID", Value: func(m *organizationv1.OrganizationMember) string { return m.PrincipalId }},
	{Header: "ROLE", Value: func(m *organizationv1.OrganizationMember) string { return m.Role }},
	{Header: "CREATED_AT", Value: func(m *organizationv1.OrganizationMember) string { return cmdutil.FormatTime(m.CreateTime) }},
}

// newMembersCommand builds `minerva organizations members ...`.
func newMembersCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{Use: "members", Short: "Manage Organization members"}
	root.AddCommand(
		newMembersAddCommand(f),
		newMembersListCommand(f),
		newMembersRemoveCommand(f),
	)
	return root
}

func newMembersAddCommand(f *cmdutil.Factory) *cobra.Command {
	var organizationID, principalID, role string
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add a member to an Organization",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			organizationID, err = cmdutil.ResolveOrganization(cmd.Context(), client.Organization, organizationID)
			if err != nil {
				return err
			}

			member, err := client.Organization.AddMember(cmd.Context(), organizationID, principalID, role)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, member, "Added %s to organization %s as %s.\n", member.PrincipalId, member.OrganizationId, member.Role)
		},
	}
	cmd.Flags().StringVar(&organizationID, "organization", "", "Organization name or ID (required)")
	cmd.Flags().StringVar(&principalID, "principal", "", "Principal ID to add (required)")
	cmd.Flags().StringVar(&role, "role", "", `member role: "owner" or "member" (required)`)
	cmd.MarkFlagRequired("organization")
	cmd.MarkFlagRequired("principal")
	cmd.MarkFlagRequired("role")
	return cmd
}

func newMembersListCommand(f *cmdutil.Factory) *cobra.Command {
	var organizationID string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List an Organization's members",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			organizationID, err = cmdutil.ResolveOrganization(cmd.Context(), client.Organization, organizationID)
			if err != nil {
				return err
			}

			items, err := cmdutil.Collect(client.Organization.ListMembers(cmd.Context(), organizationID), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, memberColumns)
		},
	}
	cmd.Flags().StringVar(&organizationID, "organization", "", "Organization name or ID (required)")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	cmd.MarkFlagRequired("organization")
	return cmd
}

func newMembersRemoveCommand(f *cmdutil.Factory) *cobra.Command {
	var organizationID, principalID string
	var yes bool
	cmd := &cobra.Command{
		Use:   "remove",
		Short: "Remove a member from an Organization",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			organizationID, err = cmdutil.ResolveOrganization(cmd.Context(), client.Organization, organizationID)
			if err != nil {
				return err
			}

			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Remove %q from organization %q?", principalID, organizationID))
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(out, "Aborted.")
				return nil
			}

			if err := client.Organization.RemoveMember(cmd.Context(), organizationID, principalID); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &organizationv1.RemoveMemberResponse{}, "Removed %q from organization %q.\n", principalID, organizationID)
		},
	}
	cmd.Flags().StringVar(&organizationID, "organization", "", "Organization name or ID (required)")
	cmd.Flags().StringVar(&principalID, "principal", "", "Principal ID to remove (required)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	cmd.MarkFlagRequired("organization")
	cmd.MarkFlagRequired("principal")
	return cmd
}
