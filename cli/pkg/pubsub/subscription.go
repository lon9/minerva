package pubsub

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	sdkpubsub "github.com/lon9/minerva/sdk/go/pubsub"
)

// resolveSubscription turns a Subscription name or id into its id. A name is
// only unique within a Topic, so topic (a name or id, may be empty) narrows
// the search when two Topics hold Subscriptions of the same name.
func resolveSubscription(ctx context.Context, c *sdkpubsub.Client, project, topic, ref string) (string, error) {
	return cmdutil.ResolveRef("Subscription", ref,
		func() iter.Seq2[*pubsubv1.Subscription, error] {
			topicID := ""
			if topic != "" {
				id, err := resolveTopic(ctx, c, project, topic)
				if err != nil {
					return func(yield func(*pubsubv1.Subscription, error) bool) { yield(nil, err) }
				}
				topicID = id
			}
			return c.ListSubscriptions(ctx, project, topicID)
		},
		(*pubsubv1.Subscription).GetSubscriptionId, (*pubsubv1.Subscription).GetName)
}

var subscriptionColumns = []cmdutil.Column[*pubsubv1.Subscription]{
	{Header: "ID", Value: func(s *pubsubv1.Subscription) string { return s.SubscriptionId }},
	{Header: "NAME", Value: func(s *pubsubv1.Subscription) string { return s.Name }},
	{Header: "TOPIC", Value: func(s *pubsubv1.Subscription) string { return s.TopicId }},
	{Header: "START_FROM", Value: func(s *pubsubv1.Subscription) string {
		return strings.TrimPrefix(s.StartFrom.String(), "START_FROM_")
	}},
	{Header: "ACK_WAIT", Value: func(s *pubsubv1.Subscription) string {
		return (time.Duration(s.AckWaitSeconds) * time.Second).String()
	}},
	{Header: "MAX_DELIVER", Value: func(s *pubsubv1.Subscription) string { return fmt.Sprint(s.MaxDeliver) }},
	{Header: "STATUS", Value: func(s *pubsubv1.Subscription) string { return cmdutil.StatusLabel(s.GetStatus()) }},
	{Header: "REASON", Value: func(s *pubsubv1.Subscription) string { return cmdutil.StatusReason(s.GetStatus()) }},
}

func printSubscriptions(cmd *cobra.Command, subs []*pubsubv1.Subscription) error {
	return cmdutil.PrintOutput(cmd, subs, subscriptionColumns)
}

// parseStartFrom maps the --start-from value to the proto enum; empty keeps
// the server default.
func parseStartFrom(s string) (pubsubv1.StartFrom, error) {
	switch s {
	case "":
		return pubsubv1.StartFrom_START_FROM_UNSPECIFIED, nil
	case "all":
		return pubsubv1.StartFrom_START_FROM_ALL, nil
	case "new":
		return pubsubv1.StartFrom_START_FROM_NEW, nil
	}
	return 0, fmt.Errorf("invalid --start-from %q: want all or new", s)
}

func newSubscriptionsCommand(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "subscriptions",
		Short: "Manage Subscriptions",
	}
	cmd.AddCommand(
		newSubscriptionsCreateCommand(f),
		newSubscriptionsGetCommand(f),
		newSubscriptionsListCommand(f),
		newSubscriptionsUpdateCommand(f),
		newSubscriptionsDeleteCommand(f),
	)
	return cmd
}

func newSubscriptionsCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, topic, startFrom string
	var ackWait time.Duration
	var maxDeliver int32
	var task string
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a Subscription on a Topic",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			start, err := parseStartFrom(startFrom)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			topicID, err := resolveTopic(cmd.Context(), client.PubSub, project, topic)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			sub, err := client.PubSub.CreateSubscription(cmd.Context(), &pubsubv1.CreateSubscriptionRequest{
				ProjectId: project, TopicId: topicID, Name: args[0],
				AckWaitSeconds: int64(ackWait / time.Second), MaxDeliver: maxDeliver, StartFrom: start, TaskId: task,
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if !wait.Wait {
				return cmdutil.PrintOutputOne(cmd, sub, subscriptionColumns)
			}
			ctx, cancel := wait.Context(cmd.Context())
			defer cancel()
			done, err := client.PubSub.WaitSubscription(ctx, project, sub.SubscriptionId, 0)
			if err != nil {
				return errors.Join(cmdutil.PrintDocument(cmd, sub), fmt.Errorf("waiting for subscription %s: %w", sub.Name, err))
			}
			if err := cmdutil.PrintOutputOne(cmd, done, subscriptionColumns); err != nil {
				return err
			}
			return cmdutil.CheckReady("subscription", sub.Name, done.GetStatus())
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&topic, "topic", "", "ACTIVE Topic (name or id) to subscribe to (required)")
	cmd.MarkFlagRequired("topic")
	cmd.Flags().DurationVar(&ackWait, "ack-wait", 0, "time before an unacknowledged message is redelivered, e.g. 30s (0 = platform default)")
	cmd.Flags().Int32Var(&maxDeliver, "max-deliver", 0, "maximum delivery attempts per message (0 = platform default)")
	cmd.Flags().StringVar(&startFrom, "start-from", "", "where delivery starts: all (retained messages too, default) or new")
	cmd.Flags().StringVar(&task, "task", "", "id of the Task that owns the Subscription and deletes it when it ends")
	wait.Add(cmd, "the Subscription to be ready")
	return cmd
}

func newSubscriptionsGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project, topic string
	cmd := &cobra.Command{
		Use:   "get <name-or-id>",
		Short: "Show a Subscription",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveSubscription(cmd.Context(), client.PubSub, project, topic, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			sub, err := client.PubSub.GetSubscription(cmd.Context(), project, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, sub, subscriptionColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&topic, "topic", "", "Topic (name or id) holding the Subscription; only needed to tell apart Subscriptions of the same name")
	return cmd
}

func newSubscriptionsListCommand(f *cmdutil.Factory) *cobra.Command {
	var project, topic string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List a Project's Subscriptions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			topicID := ""
			if topic != "" {
				topicID, err = resolveTopic(cmd.Context(), client.PubSub, project, topic)
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
			}
			items, err := cmdutil.Collect(client.PubSub.ListSubscriptions(cmd.Context(), project, topicID), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printSubscriptions(cmd, items)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&topic, "topic", "", "only Subscriptions of this Topic (name or id)")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newSubscriptionsUpdateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, topic string
	var ackWait time.Duration
	var maxDeliver int32
	cmd := &cobra.Command{
		Use:   "update <name-or-id>",
		Short: "Change a Subscription's delivery settings",
		Long: "Change a Subscription's delivery settings. Only the flags given are changed; 0 selects\n" +
			"the platform default. The Topic and the start position cannot be changed, and\n" +
			"delivery progress is kept.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			resource := &pubsubv1.Subscription{}
			var paths []string
			if cmd.Flags().Changed("ack-wait") {
				resource.AckWaitSeconds = int64(ackWait / time.Second)
				paths = append(paths, "ack_wait_seconds")
			}
			if cmd.Flags().Changed("max-deliver") {
				resource.MaxDeliver = maxDeliver
				paths = append(paths, "max_deliver")
			}
			if len(paths) == 0 {
				return fmt.Errorf("nothing to update: give --ack-wait or --max-deliver")
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveSubscription(cmd.Context(), client.PubSub, project, topic, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			var sub *pubsubv1.Subscription
			err = cmdutil.RetryOnStale(cmd.Context(), func() error {
				current, err := client.PubSub.GetSubscription(cmd.Context(), project, id)
				if err != nil {
					return err
				}
				resource.Etag = current.Etag
				sub, err = client.PubSub.UpdateSubscription(cmd.Context(), &pubsubv1.UpdateSubscriptionRequest{
					ProjectId: project, SubscriptionId: id,
					Resource: resource, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
				})
				return err
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, sub, subscriptionColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&topic, "topic", "", "Topic (name or id) holding the Subscription; only needed to tell apart Subscriptions of the same name")
	cmd.Flags().DurationVar(&ackWait, "ack-wait", 0, "time before an unacknowledged message is redelivered, e.g. 30s (0 = platform default)")
	cmd.Flags().Int32Var(&maxDeliver, "max-deliver", 0, "maximum delivery attempts per message (0 = platform default)")
	return cmd
}

func newSubscriptionsDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project, topic string
	var yes bool
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "delete <name-or-id>",
		Short: "Delete a Subscription",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveSubscription(cmd.Context(), client.PubSub, project, topic, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes,
				fmt.Sprintf("Delete Subscription %q? Messages it has not acknowledged are no longer delivered.", args[0]))
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(out, "Aborted.")
				return nil
			}
			sub, err := client.PubSub.DeleteSubscription(cmd.Context(), project, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if err := cmdutil.PrintResult(cmd, sub, "Deleted Subscription %s.\n", args[0]); err != nil {
				return err
			}
			return wait.Gone(cmd, "Subscription", args[0], func(ctx context.Context) error {
				return client.PubSub.WaitSubscriptionDeleted(ctx, project, id, 0)
			})
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&topic, "topic", "", "Topic (name or id) holding the Subscription; only needed to tell apart Subscriptions of the same name")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	wait.Add(cmd, "the Subscription to be gone")
	return cmd
}
