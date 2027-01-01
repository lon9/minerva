// Package configrevision implements the `minerva configs` command tree
// (design doc cli-sdk-design.md 6.1/6.3 章's `minerva <service> <resource>
// <verb>` naming). It is CLI-only UX (flag-to-request mapping, output
// formatting) built on top of sdk/go/config; it never calls gRPC directly
// (design doc 1/6.2 章). It is named configrevision because cli/pkg/config
// is the CLI's own profile configuration.
package configrevision

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// NewCommand builds the `minerva configs` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "configs",
		Aliases:       []string{"config"},
		Short:         "Create, inspect and delete Config revisions (environment variables for Releases and Functions)",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newCreateCommand(f),
		newGetCommand(f),
		newListCommand(f),
		newDeleteCommand(f),
	)
	return root
}
