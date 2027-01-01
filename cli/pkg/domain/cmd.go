// Package domain implements the `minerva domains` command tree (design doc
// cli-sdk-design.md 6.1/6.3 章's `minerva <service> <resource> <verb>`
// naming) for Routing Service's custom domains. It is CLI-only UX
// (flag-to-request mapping, output formatting, showing the DNS records to
// publish) built on top of sdk/go/routing; it never calls gRPC directly
// (design doc 1/6.2 章).
package domain

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// NewCommand builds the `minerva domains` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "domains",
		Short:         "Attach your own domains to web Applications and Functions",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newAddCommand(f),
		newGetCommand(f),
		newListCommand(f),
		newVerifyCommand(f),
		newDeleteCommand(f),
	)
	return root
}
