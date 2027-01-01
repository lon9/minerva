package function

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

var versionColumns = []cmdutil.Column[*functionv1.FunctionVersion]{
	{Header: "ID", Value: func(v *functionv1.FunctionVersion) string { return v.FunctionVersionId }},
	{Header: "BUILD", Value: func(v *functionv1.FunctionVersion) string { return v.BuildId }},
	{Header: "ENTRY_POINT", Value: func(v *functionv1.FunctionVersion) string { return v.EntryPoint }},
	{Header: "STATUS", Value: func(v *functionv1.FunctionVersion) string { return cmdutil.StatusLabel(v.GetStatus()) }},
	{Header: "REASON", Value: func(v *functionv1.FunctionVersion) string { return cmdutil.StatusReason(v.GetStatus()) }},
	{Header: "CREATED_AT", Value: func(v *functionv1.FunctionVersion) string { return cmdutil.FormatTime(v.CreateTime) }},
}

func printVersions(cmd *cobra.Command, versions []*functionv1.FunctionVersion) error {
	return cmdutil.PrintOutput(cmd, versions, versionColumns)
}

func newVersionsCommand(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "versions",
		Short: "Manage a Function's versions",
	}
	cmd.AddCommand(newVersionsCreateCommand(f), newVersionsGetCommand(f), newVersionsListCommand(f))
	return cmd
}

func newVersionsCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, build, entryPoint, config string
	var ctr containerFlags
	cmd := &cobra.Command{
		Use:   "create <name-or-id>",
		Short: "Create a version from a succeeded Build (no traffic until activated)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			container, err := ctr.container()
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveFunction(cmd.Context(), client.Function, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			v, err := client.Function.CreateFunctionVersion(cmd.Context(), &functionv1.CreateFunctionVersionRequest{
				ProjectId: project, EnvironmentId: environment, FunctionId: id, BuildId: build,
				EntryPoint: entryPoint, Container: container, ConfigRef: config,
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, v, "Created version %s of Function %s.\n", v.FunctionVersionId, args[0])
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	ctr.register(cmd)
	cmd.Flags().StringVar(&build, "build", "", "ID of the succeeded Build whose image the version runs (required)")
	cmd.Flags().StringVar(&entryPoint, "entry-point", "", "Functions Framework function name")
	cmd.Flags().StringVar(&config, "config", "", "ConfigRevision name in the same Environment")
	cmd.MarkFlagRequired("build")
	return cmd
}

func newVersionsGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "get <version-id>",
		Short: "Show a version",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			v, err := client.Function.GetFunctionVersion(cmd.Context(), project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, v, versionColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func newVersionsListCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var limit int
	cmd := &cobra.Command{
		Use:   "list <name-or-id>",
		Short: "List a Function's versions, newest first",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveFunction(cmd.Context(), client.Function, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			items, err := cmdutil.Collect(client.Function.ListFunctionVersions(cmd.Context(), project, environment, id), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printVersions(cmd, items)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}
