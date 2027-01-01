// Package functions implements `minerva-operator functions ...`
// (function-design.md 6章): the cross-Project view of Functions across every
// workload cluster, for capacity and abuse review. Read-only.
package functions

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

var columns = []cmdutil.Column[*functionv1.FunctionSummary]{
	{Header: "FUNCTION_ID", Value: func(fn *functionv1.FunctionSummary) string { return fn.GetFunctionId() }},
	{Header: "PROJECT_ID", Value: func(fn *functionv1.FunctionSummary) string { return fn.GetProjectId() }},
	{Header: "ENVIRONMENT_ID", Value: func(fn *functionv1.FunctionSummary) string { return fn.GetEnvironmentId() }},
	{Header: "CLUSTER", Value: func(fn *functionv1.FunctionSummary) string { return fn.GetClusterId() }},
	{Header: "NAME", Value: func(fn *functionv1.FunctionSummary) string { return fn.GetName() }},
	{Header: "HOSTNAME", Value: func(fn *functionv1.FunctionSummary) string { return fn.GetHostname() }},
	{Header: "INVOCATION_AUTH", Value: func(fn *functionv1.FunctionSummary) string { return fn.GetInvocationAuth() }},
	{Header: "ACTIVE_VERSION", Value: func(fn *functionv1.FunctionSummary) string { return fn.GetActiveVersionRef() }},
	{Header: "CREATED_AT", Value: func(fn *functionv1.FunctionSummary) string { return cmdutil.FormatTime(fn.GetCreateTime()) }},
}

// NewCommand builds `minerva-operator functions ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "functions", Short: "Inspect Functions across every Project (read-only)"}
	root.AddCommand(newListCommand(f))
	return root
}

func newListCommand(f *opfactory.Factory) *cobra.Command {
	var project string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Functions across every Project and workload cluster",
		Long: "Lists Functions of every Project on every workload cluster, ordered by cluster, Environment and Function ID. " +
			"An unreachable cluster is an error, never a shorter list.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.FunctionPlatform.ListFunctionsAcrossProjects(cmd.Context(), project), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, columns)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "only this Project's Functions")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}
