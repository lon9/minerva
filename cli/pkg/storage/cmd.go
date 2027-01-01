// Package storage implements the `minerva buckets` command tree (design doc
// cli-sdk-design.md 6.1/6.3 章's `minerva <service> <resource> <verb>`
// naming). It is CLI-only UX (confirmation prompts, output formatting) built
// on top of sdk/go/storage; it never calls gRPC directly (design doc 1/6.2
// 章).
package storage

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// NewCommand builds the `minerva buckets` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "buckets",
		Short:         "Create and manage object storage Buckets",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newCreateCommand(f),
		newGetCommand(f),
		newListCommand(f),
		newDeleteCommand(f),
		newRestoreCommand(f),
		newCredentialsCommand(f),
		newObjectsCommand(f),
	)
	return root
}
