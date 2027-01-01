package storage

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

var bucketColumns = []cmdutil.Column[*storagev1.Bucket]{
	{Header: "NAME", Value: func(b *storagev1.Bucket) string { return b.Name }},
	{Header: "PHYSICAL_NAME", Value: func(b *storagev1.Bucket) string { return b.PhysicalName }},
	{Header: "VERSIONING", Value: func(b *storagev1.Bucket) string { return fmt.Sprint(b.VersioningEnabled) }},
	{Header: "ENVIRONMENT", Value: func(b *storagev1.Bucket) string { return b.EnvironmentRef }},
	{Header: "DELETION_REQUESTED_AT", Value: func(b *storagev1.Bucket) string { return cmdutil.FormatTime(b.DeleteRequestTime) }},
	{Header: "CREATED_AT", Value: func(b *storagev1.Bucket) string { return cmdutil.FormatTime(b.CreateTime) }},
}

func newCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var task string
	var project, name, environment string
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a Bucket",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			bucket, err := client.Storage.CreateBucket(cmd.Context(), &storagev1.CreateBucketRequest{
				ProjectId: project, Name: name, EnvironmentRef: environment, TaskId: task,
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			fmt.Fprintf(cmdutil.Notes(cmd), "Created bucket %q.\n", bucket.Name)
			if !wait.Wait {
				return cmdutil.PrintDocument(cmd, bucket)
			}
			ctx, cancel := wait.Context(cmd.Context())
			defer cancel()
			done, err := cmdutil.AwaitResult(cmd, bucket, func() (*storagev1.Bucket, error) {
				return client.Storage.WaitBucket(ctx, project, bucket.Name, 0)
			})
			if err != nil {
				return fmt.Errorf("waiting for bucket %s: %w", bucket.Name, err)
			}
			return cmdutil.CheckReady("bucket", done.Name, done.GetStatus())
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&name, "name", "", "Bucket name: a DNS-1123 label of at most 63 characters (required)")
	cmdutil.AddOptionalEnvironmentFlag(cmd, f, &project, &environment, "Environment that uses the bucket (informational only)")
	cmd.MarkFlagRequired("name")
	cmd.Flags().StringVar(&task, "task", "", "id of the Task that owns the bucket and deletes it when it ends")
	wait.Add(cmd, "the Bucket to be ready")
	return cmd
}

func newGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "get <name>",
		Short: "Get a Bucket",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			bucket, err := client.Storage.GetBucket(cmd.Context(), project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, bucket, bucketColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}

func newListCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the Buckets in a Project",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.Storage.ListBuckets(cmd.Context(), project), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, bucketColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <name>",
		Short: "Request deletion of a Bucket (purged after a grace period unless restored)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Delete bucket %q?", args[0]))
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

			bucket, err := client.Storage.DeleteBucket(cmd.Context(), project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, bucket, "Requested deletion of bucket %q; run `minerva buckets restore %s --project %s` before the grace period ends to undo.\n", args[0], args[0], project)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

func newRestoreCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "restore <name>",
		Short: "Cancel a pending Bucket deletion",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			bucket, err := client.Storage.RestoreBucket(cmd.Context(), project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, bucket, "Restored bucket %q.\n", args[0])
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}
