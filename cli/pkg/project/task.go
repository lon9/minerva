package project

import (
	"fmt"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

var taskColumns = slices.Concat(
	[]cmdutil.Column[*projectv1.Task]{
		{Header: "ID", Value: func(t *projectv1.Task) string { return t.TaskId }},
		{Header: "DESCRIPTION", Value: func(t *projectv1.Task) string { return t.Description }},
		{Header: "PARENT", Value: func(t *projectv1.Task) string { return t.ParentTaskId }},
	},
	cmdutil.StatusColumns(func(t *projectv1.Task) *commonv1.ResourceStatus { return t.GetStatus() }),
	[]cmdutil.Column[*projectv1.Task]{
		{Header: "EXPIRES_AT", Value: func(t *projectv1.Task) string { return cmdutil.FormatTime(t.ExpireTime) }},
	},
)

// newTasksCommand builds `minerva project tasks ...` (ADR-0157).
func newTasksCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:   "tasks",
		Short: "Manage Tasks: temporary work that deletes its Environments when it ends",
	}
	root.AddCommand(
		newTasksCreateCommand(f),
		newTasksGetCommand(f),
		newTasksListCommand(f),
		newTasksExtendCommand(f),
		newTasksCloseCommand(f),
	)
	return root
}

func newTasksCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, description, parent, requestID string
	var ttl time.Duration
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a Task",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			task, err := client.Project.CreateTask(cmd.Context(), &projectv1.CreateTaskRequest{
				ProjectId: project, Description: description, ParentTaskId: parent, TtlSeconds: int32(ttl.Seconds()), RequestId: requestID,
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, task, "Created task %s, expiring at %s.\nAdd an Environment with: minerva project environments create --task %s\n",
				task.TaskId, cmdutil.FormatTime(task.ExpireTime), task.TaskId)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&description, "description", "", "what the work is for; kept after the task, so no secrets (required)")
	cmd.Flags().StringVar(&parent, "parent", "", "id of the parent Task")
	cmd.Flags().DurationVar(&ttl, "ttl", 0, "time until the Task expires, 5m to 168h (default 24h)")
	cmd.MarkFlagRequired("description")
	cmd.Flags().StringVar(&requestID, "request-id", "", "Idempotency key (at most 128 characters): retrying with the same value returns the Task the first call created")
	return cmd
}

func newTasksGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "get <task-id>",
		Short: "Get a Task",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			task, err := client.Project.GetTask(cmd.Context(), project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, task, taskColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}

func newTasksListCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Tasks, newest first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.Project.ListTasks(cmd.Context(), project), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, taskColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newTasksExtendCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var ttl time.Duration
	cmd := &cobra.Command{
		Use:   "extend <task-id>",
		Short: "Move a Task's expiry later",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			task, err := client.Project.ExtendTask(cmd.Context(), &projectv1.ExtendTaskRequest{ProjectId: project, TaskId: args[0], TtlSeconds: int32(ttl.Seconds())})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, task, "Task %s now expires at %s.\n", task.TaskId, cmdutil.FormatTime(task.ExpireTime))
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().DurationVar(&ttl, "ttl", 0, "new time until the Task expires (required)")
	cmd.MarkFlagRequired("ttl")
	return cmd
}

func newTasksCloseCommand(f *cmdutil.Factory) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "close <task-id>",
		Short: "Close a Task and permanently delete its Environments",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes,
				fmt.Sprintf("Close task %s? Its Environments, including Databases and KV data, are permanently deleted.", args[0]))
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(out, "Aborted.")
				return nil
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			task, err := client.Project.CloseTask(cmd.Context(), args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, task, "Closing task %s; its Environments are being deleted.\n", args[0])
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}
