// Package organizations implements `minerva-operator organizations ...`
// (organization-service-design.md 3.2章): the Operator view of the
// trusted-system-service-only OrganizationPlatformAdminService - membership
// checks, reverse lookups, member listing and the bootstrap platform
// membership.
package organizations

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
)

// trustedOnlyNote is appended to the Long help of every command here.
const trustedOnlyNote = " Trusted system services only: the call succeeds only when the credential belongs to a registered " +
	"trusted system service; an Operator credential is refused with PermissionDenied."

// NewCommand builds `minerva-operator organizations ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "organizations", Short: "Query Organization membership (trusted system services only)"}
	root.AddCommand(
		newCheckMembershipCommand(f),
		newListForPrincipalCommand(f),
		newMembersCommand(f),
		newEnsurePlatformMembershipCommand(f),
	)
	return root
}

// idRow is one ID printed by a list command.
type idRow struct {
	ID string `json:"id" yaml:"id"`
}

var idColumns = []cmdutil.Column[idRow]{
	{Header: "ID", Value: func(r idRow) string { return r.ID }},
}

func newCheckMembershipCommand(f *opfactory.Factory) *cobra.Command {
	var organizationID, principalID string
	cmd := &cobra.Command{
		Use:   "check-membership",
		Short: "Report whether a principal is a member of an Organization (read-only)",
		Long:  "Prints \"true <role>\" (role is owner or member) or \"false\"." + trustedOnlyNote,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			isMember, role, err := client.OrganizationPlatform.CheckMembership(cmd.Context(), organizationID, principalID)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			text := "false\n"
			if isMember {
				text = "true " + role + "\n"
			}
			return cmdutil.PrintResult(cmd, &organizationv1.CheckMembershipResponse{IsMember: isMember, Role: role}, "%s", text)
		},
	}
	cmd.Flags().StringVar(&organizationID, "organization", "", "Organization ID (required)")
	cmd.Flags().StringVar(&principalID, "principal", "", "principal ID to check (required)")
	cmd.MarkFlagRequired("organization")
	cmd.MarkFlagRequired("principal")
	return cmd
}

func newListForPrincipalCommand(f *opfactory.Factory) *cobra.Command {
	var principalID string
	cmd := &cobra.Command{
		Use:   "list-for-principal",
		Short: "List the Organizations a principal belongs to (read-only)",
		Long:  "Reverse lookup of membership." + trustedOnlyNote,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			ids, err := client.OrganizationPlatform.ListOrganizationIDsForPrincipal(cmd.Context(), principalID)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.Print(cmd.OutOrStdout(), format, toIDRows(ids), idColumns)
		},
	}
	cmd.Flags().StringVar(&principalID, "principal", "", "principal ID (required)")
	cmd.MarkFlagRequired("principal")
	return cmd
}

func newMembersCommand(f *opfactory.Factory) *cobra.Command {
	var organizationID string
	var limit int
	cmd := &cobra.Command{
		Use:   "members",
		Short: "List the principal IDs of an Organization's members (read-only)",
		Long:  "Lists member principal IDs, following pages." + trustedOnlyNote,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			ids, err := cmdutil.Collect(client.OrganizationPlatform.ListMemberPrincipalIDs(cmd.Context(), organizationID), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.Print(cmd.OutOrStdout(), format, toIDRows(ids), idColumns)
		},
	}
	cmd.Flags().StringVar(&organizationID, "organization", "", "Organization ID (required)")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	cmd.MarkFlagRequired("organization")
	return cmd
}

func newEnsurePlatformMembershipCommand(f *opfactory.Factory) *cobra.Command {
	var principalID string
	cmd := &cobra.Command{
		Use:   "ensure-platform-membership",
		Short: "Add a principal as an owner of the platform Organization (idempotent)",
		Long: "Adds the principal as an owner of the fixed platform Organization. Idempotent. Built for the bootstrap " +
			"Operator's login path, so run it only when that membership is intended." + trustedOnlyNote,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.OrganizationPlatform.EnsurePlatformOrganizationMembership(cmd.Context(), principalID); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &organizationv1.EnsurePlatformOrganizationMembershipResponse{}, "Ensured platform organization membership for %s.\n", principalID)
		},
	}
	cmd.Flags().StringVar(&principalID, "principal", "", "principal ID to make an owner (required)")
	cmd.MarkFlagRequired("principal")
	return cmd
}

// toIDRows never returns nil, so -o json prints "[]" for an empty list.
func toIDRows(ids []string) []idRow {
	rows := make([]idRow, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, idRow{ID: id})
	}
	return rows
}
