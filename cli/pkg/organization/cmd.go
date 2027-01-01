// Package organization implements the `minerva organizations` command tree
// (design doc cli-sdk-design.md 6.1/6.3 章's `minerva <service> <resource>
// <verb>` naming). It is CLI-only UX (confirmation prompts, output
// formatting) built on top of sdk/go/organization; it never calls gRPC
// directly (design doc 1/6.2 章). It only covers the tenant-facing
// OrganizationService - the internal-only OrganizationPlatformAdminService
// has no CLI/SDK surface (organization-service-design.md 3 章).
package organization

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// NewCommand builds the `minerva organizations` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "organizations",
		Short:         "Create and manage Organizations and their members",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newCreateCommand(f),
		newGetCommand(f),
		newListCommand(f),
		newMembersCommand(f),
	)
	return root
}
