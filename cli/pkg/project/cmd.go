// Package project implements the `minerva project` command tree (design doc
// cli-sdk-design.md 6.1/6.3 章's `minerva <service> <resource> <verb>`
// naming, matching the service's own concrete example). It is CLI-only UX
// (confirmation prompts, output formatting) built on top of sdk/go/project;
// it never calls gRPC directly (design doc 1/6.2 章).
package project

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// NewCommand builds the `minerva project` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "projects",
		Aliases:       []string{"project"},
		Short:         "Manage Projects and Environments",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newCreateCommand(f),
		newGetCommand(f),
		newListCommand(f),
		newUpdateCommand(f),
		newDeleteCommand(f),
		newUndeleteCommand(f),
		newEnvironmentsCommand(f),
		newTasksCommand(f),
		newServicesCommand(f),
		newQuotaCommand(f),
	)
	return root
}
