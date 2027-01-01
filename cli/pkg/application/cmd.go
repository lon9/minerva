// Package application implements the `minerva applications` command tree
// (design doc cli-sdk-design.md 6.1/6.3 章's `minerva <service> <resource>
// <verb>` naming). It is CLI-only UX (confirmation prompts, output
// formatting) built on top of sdk/go/application; it never calls gRPC
// directly (design doc 1/6.2 章). It only covers the tenant-facing
// ApplicationService - ApplicationPlatformService is internal-only.
package application

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// NewCommand builds the `minerva applications` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "applications",
		Short:         "Create and manage Applications",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newCreateCommand(f),
		newGetCommand(f),
		newProxyCommand(f),
		newListCommand(f),
		newUpdateCommand(f),
		newRotateWebhookSecretCommand(f),
		newAutoActivateCommand(f),
		newSuspendCommand(f),
		newResumeCommand(f),
		newDeleteCommand(f),
	)
	return root
}
