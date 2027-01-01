package pubsub

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	sdkpubsub "github.com/lon9/minerva/sdk/go/pubsub"
)

const stdinPath = "-"

var messageColumns = []cmdutil.Column[*pubsubv1.TopicMessage]{
	{Header: "SEQUENCE", Value: func(m *pubsubv1.TopicMessage) string { return fmt.Sprint(m.Sequence) }},
	{Header: "PUBLISHED", Value: func(m *pubsubv1.TopicMessage) string { return cmdutil.FormatTime(m.PublishTime) }},
	{Header: "HEADERS", Value: func(m *pubsubv1.TopicMessage) string { return formatHeaders(m.Headers) }},
	{Header: "DATA", Value: func(m *pubsubv1.TopicMessage) string { return string(m.Data) }},
}

func newMessagesCommand(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "messages",
		Short: "Publish a test message to a Topic or peek at its retained messages",
	}
	cmd.AddCommand(newMessagesPublishCommand(f), newMessagesPeekCommand(f))
	return cmd
}

func newMessagesPublishCommand(f *cmdutil.Factory) *cobra.Command {
	var project, data, file, requestID string
	var headers []string
	cmd := &cobra.Command{
		Use:   "publish <name-or-id>",
		Short: "Publish one test message to a Topic (production publishers use a PUBLISHER credential)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			payload, err := readPayload(cmd, data, file)
			if err != nil {
				return err
			}
			parsed, err := parseHeaderFlags(headers)
			if err != nil {
				return err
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
			seq, err := client.PubSub.PublishMessage(cmd.Context(), project, id, payload, parsed, sdkpubsub.WithPublishRequestID(requestID))
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &pubsubv1.PublishMessageResponse{Sequence: seq}, "published as sequence %d\n", seq)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&data, "data", "", "message payload")
	cmd.Flags().StringVar(&file, "file", "", `read the payload from a file ("-" for stdin)`)
	cmd.Flags().StringArrayVar(&headers, "header", nil, "message header as name=value or name: value (repeatable)")
	cmd.Flags().StringVar(&requestID, "request-id", "", "Idempotency key (at most 128 characters): retrying with the same value within 2 minutes publishes no second message")
	return cmd
}

func newMessagesPeekCommand(f *cmdutil.Factory) *cobra.Command {
	var project, subscription string
	var from uint64
	var limit int32
	cmd := &cobra.Command{
		Use:   "peek <name-or-id>",
		Short: "Show retained messages of a Topic without consuming them",
		Long: "Reads retained messages without touching any Subscription's delivery state.\n" +
			"With --subscription (and no --from-sequence) it starts after what that Subscription has acknowledged.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			topicID, err := resolveTopic(cmd.Context(), client.PubSub, project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			subscriptionID := subscription
			if subscription != "" {
				if subscriptionID, err = resolveSubscription(cmd.Context(), client.PubSub, project, args[0], subscription); err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
			}
			res, err := client.PubSub.PeekMessages(cmd.Context(), &pubsubv1.PeekMessagesRequest{
				ProjectId: project, TopicId: topicID, SubscriptionId: subscriptionID, StartSequence: from, Limit: limit,
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			if subscription != "" && format == cmdutil.FormatTable {
				if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "acknowledged up to sequence %d\n", res.AckFloorSequence); err != nil {
					return err
				}
			}
			return cmdutil.Print(cmd.OutOrStdout(), format, res.Messages, messageColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&subscription, "subscription", "", "show what this Subscription has not acknowledged yet")
	cmd.Flags().Uint64Var(&from, "from-sequence", 0, "first stream sequence to read (0 = oldest retained, or the Subscription's pending position)")
	cmd.Flags().Int32Var(&limit, "limit", 0, "maximum messages (0 = server default, at most 100)")
	return cmd
}

// readPayload returns the --data string or the --file contents; exactly one is required.
func readPayload(cmd *cobra.Command, data, file string) ([]byte, error) {
	hasData, hasFile := cmd.Flags().Changed("data"), file != ""
	switch {
	case hasData == hasFile:
		return nil, fmt.Errorf("give the payload with exactly one of --data or --file")
	case hasData:
		return []byte(data), nil
	case file == stdinPath:
		return io.ReadAll(cmd.InOrStdin())
	default:
		return os.ReadFile(file)
	}
}

// parseHeaderFlags accepts name=value or name: value, whichever separator comes first.
func parseHeaderFlags(flags []string) (map[string]string, error) {
	if len(flags) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(flags))
	for _, h := range flags {
		at := strings.IndexAny(h, "=:")
		if at <= 0 {
			return nil, fmt.Errorf("invalid --header %q: write it as name=value", h)
		}
		out[strings.TrimSpace(h[:at])] = strings.TrimSpace(h[at+1:])
	}
	return out, nil
}

func formatHeaders(headers map[string]string) string {
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, len(names))
	for i, name := range names {
		parts[i] = name + "=" + headers[name]
	}
	return strings.Join(parts, ",")
}
