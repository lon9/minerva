// Package build implements the `minerva builds` command tree (design doc
// cli-sdk-design.md 6.1/6.3 章's `minerva <service> <resource> <verb>`
// naming). It is CLI-only UX (flag-to-request mapping, output formatting)
// built on top of sdk/go/build; it never calls gRPC directly (design doc
// 1/6.2 章).
package build

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// NewCommand builds the `minerva builds` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "builds",
		Short:         "Trigger and inspect Builds",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newTriggerCommand(f),
		newGetCommand(f),
		newCancelCommand(f),
		newLogsCommand(f),
		newListCommand(f),
	)
	return root
}
