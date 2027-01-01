// Package workloadobs implements the `minerva workloads` command tree
// (design doc cli-sdk-design.md 6.1/6.3 章's `minerva <service> <resource>
// <verb>` naming): read-only runtime logs and metrics of a workload
// (workload-observability-design.md). It is CLI-only UX (flag parsing, output
// formatting) built on top of sdk/go/workloadobs; it never calls gRPC
// directly (design doc 1/6.2 章). v1 only addresses Applications.
package workloadobs

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// NewCommand builds the `minerva workloads` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "workloads",
		Short:         "Read runtime logs and metrics of your workloads",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newLogsCommand(f),
		newMetricsCommand(f),
	)
	return root
}
