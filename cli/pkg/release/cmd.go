// Package release implements the `minerva releases` command tree (design doc
// cli-sdk-design.md 6.1/6.3 章's `minerva <service> <resource> <verb>`
// naming). It is CLI-only UX (flag-to-request mapping, output formatting)
// built on top of sdk/go/release; it never calls gRPC directly (design doc
// 1/6.2 章).
package release

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// NewCommand builds the `minerva releases` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "releases",
		Short:         "Create, inspect, promote and roll back Releases",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newCreateCommand(f),
		newGetCommand(f),
		newListCommand(f),
		newPromoteCommand(f),
		newRollbackCommand(f),
	)
	return root
}
