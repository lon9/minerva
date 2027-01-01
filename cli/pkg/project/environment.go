package project

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"slices"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	sdkproject "github.com/lon9/minerva/sdk/go/project"
)

// resolveEnvironment turns an Environment name or id into its id. A name is
// only unique within a Project, so it needs project.
func resolveEnvironment(ctx context.Context, c *sdkproject.Client, project, ref string) (string, error) {
	return cmdutil.ResolveRef("Environment", ref,
		func() iter.Seq2[*projectv1.Environment, error] {
			if project == "" {
				return func(yield func(*projectv1.Environment, error) bool) {
					yield(nil, errors.New("--project is required to give an Environment by name"))
				}
			}
			return c.ListEnvironments(ctx, project)
		},
		(*projectv1.Environment).GetEnvironmentId, (*projectv1.Environment).GetName)
}

var environmentColumns = slices.Concat(
	[]cmdutil.Column[*projectv1.Environment]{
		{Header: "ID", Value: func(e *projectv1.Environment) string { return e.EnvironmentId }},
		{Header: "PROJECT", Value: func(e *projectv1.Environment) string { return e.ProjectId }},
		{Header: "NAME", Value: func(e *projectv1.Environment) string { return e.Name }},
		{Header: "TASK", Value: func(e *projectv1.Environment) string { return e.TaskId }},
	},
	cmdutil.StatusColumns(func(e *projectv1.Environment) *commonv1.ResourceStatus { return e.GetStatus() }),
	[]cmdutil.Column[*projectv1.Environment]{
		{Header: "CREATED_AT", Value: func(e *projectv1.Environment) string { return cmdutil.FormatTime(e.CreateTime) }},
	},
)

// newEnvironmentsCommand builds `minerva project environments ...`.
func newEnvironmentsCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{Use: "environments", Short: "Manage Environments"}
	root.AddCommand(
		newEnvironmentsCreateCommand(f),
		newEnvironmentsGetCommand(f),
		newEnvironmentsListCommand(f),
		newEnvironmentsUpdateCommand(f),
		newEnvironmentsDeleteCommand(f),
	)
	return root
}

func newEnvironmentsCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, name, task string
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an Environment",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			env, err := client.Project.CreateEnvironment(cmd.Context(), &projectv1.CreateEnvironmentRequest{ProjectId: project, Name: name, TaskId: task})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			fmt.Fprintf(cmdutil.Notes(cmd), "Created environment %q (id %s).\n", env.Name, env.EnvironmentId)
			if !wait.Wait {
				return cmdutil.PrintDocument(cmd, env)
			}
			ctx, cancel := wait.Context(cmd.Context())
			defer cancel()
			done, err := cmdutil.AwaitResult(cmd, env, func() (*projectv1.Environment, error) {
				return client.Project.WaitEnvironment(ctx, project, env.EnvironmentId, 0)
			})
			if err != nil {
				return fmt.Errorf("waiting for environment %s: %w", env.EnvironmentId, err)
			}
			return cmdutil.CheckReady("environment", env.Name, done.GetStatus(), "AwaitingProvisioning", "NoWorkloadServiceEnabled")
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&name, "name", "", "Environment name (required)")
	cmd.Flags().StringVar(&task, "task", "", "id of the Task that owns the Environment and deletes it when it ends")
	cmd.MarkFlagRequired("name")
	wait.Add(cmd, "the Environment to be provisioned (it stays in progress until its first workload)")
	return cmd
}

func newEnvironmentsGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "get <name-or-id>",
		Short: "Get an Environment",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveEnvironment(cmd.Context(), client.Project, project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			env, err := client.Project.GetEnvironment(cmd.Context(), project, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, env, environmentColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}

func newEnvironmentsListCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Environments",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.Project.ListEnvironments(cmd.Context(), project), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, environmentColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newEnvironmentsUpdateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, name string
	cmd := &cobra.Command{
		Use:   "update <name-or-id>",
		Short: "Rename an Environment",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveEnvironment(cmd.Context(), client.Project, project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			var env *projectv1.Environment
			err = cmdutil.RetryOnStale(cmd.Context(), func() error {
				current, err := client.Project.GetEnvironment(cmd.Context(), project, id)
				if err != nil {
					return err
				}
				env, err = client.Project.UpdateEnvironment(cmd.Context(), &projectv1.UpdateEnvironmentRequest{
					ProjectId: project, EnvironmentId: id, Resource: &projectv1.Environment{Name: name, Etag: current.Etag}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
				})
				return err
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, env, "Renamed environment %s to %q.\n", env.EnvironmentId, env.Name)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&name, "name", "", "new Environment name (required)")
	cmd.MarkFlagRequired("name")
	return cmd
}

func newEnvironmentsDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <name-or-id>",
		Short: "Delete an Environment",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveEnvironment(cmd.Context(), client.Project, project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Delete environment %q?", args[0]))
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(out, "Aborted.")
				return nil
			}
			if err := client.Project.DeleteEnvironment(cmd.Context(), project, id); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &projectv1.DeleteEnvironmentResponse{}, "Deleted environment %q.\n", args[0])
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}
