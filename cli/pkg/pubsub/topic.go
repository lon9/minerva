package pubsub

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"time"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	sdkpubsub "github.com/lon9/minerva/sdk/go/pubsub"
)

// resolveTopic turns a Topic name or id into its id.
func resolveTopic(ctx context.Context, c *sdkpubsub.Client, project, ref string) (string, error) {
	return cmdutil.ResolveRef("Topic", ref,
		func() iter.Seq2[*pubsubv1.Topic, error] { return c.ListTopics(ctx, project) },
		(*pubsubv1.Topic).GetTopicId, (*pubsubv1.Topic).GetName)
}

var topicColumns = []cmdutil.Column[*pubsubv1.Topic]{
	{Header: "ID", Value: func(t *pubsubv1.Topic) string { return t.TopicId }},
	{Header: "NAME", Value: func(t *pubsubv1.Topic) string { return t.Name }},
	{Header: "RETENTION", Value: func(t *pubsubv1.Topic) string {
		return (time.Duration(t.RetentionSeconds) * time.Second).String()
	}},
	{Header: "MAX_BYTES", Value: func(t *pubsubv1.Topic) string { return fmt.Sprint(t.MaxBytes) }},
	{Header: "STATUS", Value: func(t *pubsubv1.Topic) string { return cmdutil.StatusLabel(t.GetStatus()) }},
	{Header: "REASON", Value: func(t *pubsubv1.Topic) string { return cmdutil.StatusReason(t.GetStatus()) }},
	{Header: "CREATED", Value: func(t *pubsubv1.Topic) string { return cmdutil.FormatTime(t.CreateTime) }},
}

func printTopics(cmd *cobra.Command, topics []*pubsubv1.Topic) error {
	return cmdutil.PrintOutput(cmd, topics, topicColumns)
}

func newTopicsCommand(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "topics",
		Short: "Manage Topics",
	}
	cmd.AddCommand(
		newTopicsCreateCommand(f),
		newTopicsGetCommand(f),
		newTopicsListCommand(f),
		newTopicsUpdateCommand(f),
		newTopicsDeleteCommand(f),
	)
	return cmd
}

func newTopicsCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var retention time.Duration
	var maxBytes, maxMsgBytes int64
	var task string
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a Topic",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			topic, err := client.PubSub.CreateTopic(cmd.Context(), &pubsubv1.CreateTopicRequest{
				ProjectId: project, Name: args[0],
				RetentionSeconds: int64(retention / time.Second), MaxBytes: maxBytes, MaxMsgBytes: maxMsgBytes, TaskId: task,
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if !wait.Wait {
				return cmdutil.PrintOutputOne(cmd, topic, topicColumns)
			}
			ctx, cancel := wait.Context(cmd.Context())
			defer cancel()
			done, err := client.PubSub.WaitTopic(ctx, project, topic.TopicId, 0)
			if err != nil {
				return errors.Join(cmdutil.PrintDocument(cmd, topic), fmt.Errorf("waiting for topic %s: %w", topic.Name, err))
			}
			if err := cmdutil.PrintOutputOne(cmd, done, topicColumns); err != nil {
				return err
			}
			return cmdutil.CheckReady("topic", topic.Name, done.GetStatus())
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().DurationVar(&retention, "retention", 0, "how long messages are kept, e.g. 24h (0 = platform default)")
	cmd.Flags().Int64Var(&maxBytes, "max-bytes", 0, "total bytes the Topic may retain (0 = platform default)")
	cmd.Flags().Int64Var(&maxMsgBytes, "max-msg-bytes", 0, "largest accepted message in bytes (0 = platform default)")
	cmd.Flags().StringVar(&task, "task", "", "id of the Task that owns the Topic and deletes it when it ends")
	wait.Add(cmd, "the Topic to be ready")
	return cmd
}

func newTopicsGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "get <name-or-id>",
		Short: "Show a Topic",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveTopic(cmd.Context(), client.PubSub, project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			topic, err := client.PubSub.GetTopic(cmd.Context(), project, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, topic, topicColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}

func newTopicsListCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List a Project's Topics",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.PubSub.ListTopics(cmd.Context(), project), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printTopics(cmd, items)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newTopicsUpdateCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var retention time.Duration
	var maxBytes, maxMsgBytes int64
	cmd := &cobra.Command{
		Use:   "update <name-or-id>",
		Short: "Change a Topic's limits",
		Long: "Change a Topic's limits. Only the flags given are changed; 0 selects the platform default.\n" +
			"Retained messages are kept, but lowering --retention or --max-bytes discards the\n" +
			"messages beyond the new limit once the Stream is reconciled.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			resource := &pubsubv1.Topic{}
			var paths []string
			if cmd.Flags().Changed("retention") {
				resource.RetentionSeconds = int64(retention / time.Second)
				paths = append(paths, "retention_seconds")
			}
			if cmd.Flags().Changed("max-bytes") {
				resource.MaxBytes = maxBytes
				paths = append(paths, "max_bytes")
			}
			if cmd.Flags().Changed("max-msg-bytes") {
				resource.MaxMsgBytes = maxMsgBytes
				paths = append(paths, "max_msg_bytes")
			}
			if len(paths) == 0 {
				return fmt.Errorf("nothing to update: give --retention, --max-bytes or --max-msg-bytes")
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveTopic(cmd.Context(), client.PubSub, project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			var topic *pubsubv1.Topic
			err = cmdutil.RetryOnStale(cmd.Context(), func() error {
				current, err := client.PubSub.GetTopic(cmd.Context(), project, id)
				if err != nil {
					return err
				}
				resource.Etag = current.Etag
				topic, err = client.PubSub.UpdateTopic(cmd.Context(), &pubsubv1.UpdateTopicRequest{
					ProjectId: project, TopicId: id,
					Resource: resource, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
				})
				return err
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, topic, topicColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().DurationVar(&retention, "retention", 0, "how long messages are kept, e.g. 24h (0 = platform default)")
	cmd.Flags().Int64Var(&maxBytes, "max-bytes", 0, "total bytes the Topic may retain (0 = platform default)")
	cmd.Flags().Int64Var(&maxMsgBytes, "max-msg-bytes", 0, "largest accepted message in bytes (0 = platform default)")
	return cmd
}

func newTopicsDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var yes bool
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "delete <name-or-id>",
		Short: "Delete a Topic, its Subscriptions and its retained messages",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveTopic(cmd.Context(), client.PubSub, project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes,
				fmt.Sprintf("Delete Topic %q? Its Subscriptions and retained messages are discarded.", args[0]))
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(out, "Aborted.")
				return nil
			}
			topic, err := client.PubSub.DeleteTopic(cmd.Context(), project, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if err := cmdutil.PrintResult(cmd, topic, "Deleted Topic %s.\n", args[0]); err != nil {
				return err
			}
			return wait.Gone(cmd, "Topic", args[0], func(ctx context.Context) error {
				return client.PubSub.WaitTopicDeleted(ctx, project, id, 0)
			})
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	wait.Add(cmd, "the Topic to be gone")
	return cmd
}
