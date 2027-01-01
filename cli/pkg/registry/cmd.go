// Package registry implements the `minerva repositories` command tree (design
// doc cli-sdk-design.md 6.1/6.3 章's `minerva <service> <resource> <verb>`
// naming). It is CLI-only UX (flag-to-request mapping, confirmation prompts,
// output formatting) built on top of sdk/go/registry; it never calls gRPC
// directly (design doc 1/6.2 章). docker login/push/pull are not wrapped
// here: they talk to the registry's /token endpoint directly.
package registry

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// NewCommand builds the `minerva repositories` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "repositories",
		Short:         "Inspect and delete container image repositories and tags",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newListCommand(f),
		newDeleteCommand(f),
		newTagsCommand(f),
	)
	return root
}
