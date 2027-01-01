package function

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/sdk/go/function"
)

// resolveFunction turns a Function name or id into its id.
func resolveFunction(ctx context.Context, c *function.Client, project, environment, ref string) (string, error) {
	return cmdutil.ResolveFunction(ctx, c, project, environment, ref)
}

var functionColumns = []cmdutil.Column[*functionv1.Function]{
	{Header: "ID", Value: func(fn *functionv1.Function) string { return fn.FunctionId }},
	{Header: "NAME", Value: func(fn *functionv1.Function) string { return fn.Name }},
	{Header: "STATUS", Value: func(fn *functionv1.Function) string { return cmdutil.StatusLabel(fn.GetStatus()) }},
	{Header: "REASON", Value: func(fn *functionv1.Function) string { return cmdutil.StatusReason(fn.GetStatus()) }},
	{Header: "DISPLAY_NAME", Value: func(fn *functionv1.Function) string { return fn.GetSettings().GetDisplayName() }},
	{Header: "AUTH", Value: func(fn *functionv1.Function) string { return authName(fn.GetSettings().GetInvocationAuth()) }},
	{Header: "ACTIVE_VERSION", Value: func(fn *functionv1.Function) string { return fn.ActiveVersionRef }},
	{Header: "CURRENT_VERSION", Value: func(fn *functionv1.Function) string { return fn.CurrentVersionRef }},
	{Header: "TRIGGERS", Value: triggersSummary},
	{Header: "URL", Value: functionURL},
	{Header: "CREATED_AT", Value: func(fn *functionv1.Function) string { return cmdutil.FormatTime(fn.CreateTime) }},
}

// functionURL is the public endpoint, "" until the Orchestrator has recorded
// the hostname.
func functionURL(fn *functionv1.Function) string {
	return cmdutil.PublicURL(fn.Hostname)
}

// triggersSummary is "" without triggers, "ok" when every trigger is Running,
// and otherwise lists the others as name:State (Pending: not yet reported on).
func triggersSummary(fn *functionv1.Function) string {
	triggers := fn.GetSettings().GetTriggers()
	if len(triggers) == 0 {
		return ""
	}
	states := make(map[string]string, len(fn.GetTriggerStatuses()))
	for _, st := range fn.GetTriggerStatuses() {
		states[st.GetName()] = st.GetState()
	}
	var notRunning []string
	for _, t := range triggers {
		state := states[t.GetName()]
		if state == "" {
			state = "Pending"
		}
		if state != "Running" {
			notRunning = append(notRunning, t.GetName()+":"+state)
		}
	}
	if len(notRunning) == 0 {
		return "ok"
	}
	return strings.Join(notRunning, ",")
}

func printFunctions(cmd *cobra.Command, fns []*functionv1.Function) error {
	return cmdutil.PrintOutput(cmd, fns, functionColumns)
}

func newCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, name string
	var settings settingsFlags
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a Function",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			s := &functionv1.FunctionSettings{}
			if err := settings.apply(cmd, s); err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if s.DisplayName == "" {
				s.DisplayName = name
			}
			fn, err := client.Function.CreateFunction(cmd.Context(), &functionv1.CreateFunctionRequest{
				ProjectId: project, EnvironmentId: environment, Name: name, Settings: s,
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, fn, functionColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&name, "name", "", "unique name in the Environment, shared with Applications (required): a DNS-1035 label of at most 40 characters; immutable. It is the base of the public hostname")
	settings.register(cmd)
	cmd.MarkFlagRequired("name")
	return cmd
}

func newGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "get <name-or-id>",
		Short: "Show a Function",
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
			fn, err := client.Function.GetFunction(cmd.Context(), project, environment, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, fn, functionColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func newListCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Functions in an Environment",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.Function.ListFunctions(cmd.Context(), project, environment), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printFunctions(cmd, items)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newUpdateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var settings settingsFlags
	cmd := &cobra.Command{
		Use:   "update <name-or-id>",
		Short: "Change a Function's settings",
		Long: "Change a Function's settings. Only the settings you give flags for are changed; the rest are kept.\n" +
			"The name cannot be changed. If the Function changes while it is being updated, it is read again.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !anyChanged(cmd, settingFlagNames...) {
				return fmt.Errorf("no setting flag given: nothing to update")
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
			var fn *functionv1.Function
			err = cmdutil.RetryOnStale(cmd.Context(), func() error {
				current, err := client.Function.GetFunction(cmd.Context(), project, environment, id)
				if err != nil {
					return err
				}
				next := current.Settings
				if next == nil {
					next = &functionv1.FunctionSettings{}
				}
				if err := settings.apply(cmd, next); err != nil {
					return err
				}
				fn, err = client.Function.UpdateFunction(cmd.Context(), &functionv1.UpdateFunctionRequest{
					ProjectId: project, EnvironmentId: environment, FunctionId: id,
					Resource:   &functionv1.Function{Etag: current.Etag, Settings: next},
					UpdateMask: &fieldmaskpb.FieldMask{Paths: settings.maskPaths(cmd)},
				})
				return err
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, fn, functionColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	settings.register(cmd)
	return cmd
}

func newDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <name-or-id>",
		Short: "Delete a Function, its versions, schedules and endpoint",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveFunction(cmd.Context(), client.Function, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes,
				fmt.Sprintf("Delete Function %q? Its versions, schedules and public endpoint are removed.", args[0]))
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(out, "Aborted.")
				return nil
			}
			if err := client.Function.DeleteFunction(cmd.Context(), project, environment, id); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &functionv1.DeleteFunctionResponse{}, "Deleted Function %s.\n", args[0])
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}
