// Package metering implements the `minerva usage` command tree (design doc
// cli-sdk-design.md 6.1/6.3 章's `minerva <service> <resource> <verb>` naming):
// read-only metered usage of a Project (metering-service-design.md 6.1). It is
// CLI-only UX (flag parsing, unit conversion, output formatting) built on top
// of sdk/go/metering; it never calls gRPC directly (design doc 1/6.2 章).
package metering

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// NewCommand builds the `minerva usage` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "usage",
		Short:         "Read the metered usage of your Projects",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newGetCommand(f),
		newMetersCommand(f),
	)
	return root
}
