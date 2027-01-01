package notification

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
	sdknotification "github.com/lon9/minerva/sdk/go/notification"
)

var notificationColumns = []cmdutil.Column[*notificationv1.Notification]{
	{Header: "ID", Value: func(n *notificationv1.Notification) string { return n.NotificationId }},
	{Header: "OCCURRED_AT", Value: func(n *notificationv1.Notification) string { return cmdutil.FormatTime(n.OccurTime) }},
	{Header: "EVENT_TYPE", Value: func(n *notificationv1.Notification) string { return n.EventType }},
	{Header: "SOURCE_SERVICE", Value: func(n *notificationv1.Notification) string { return n.SourceService }},
	{Header: "TARGET", Value: func(n *notificationv1.Notification) string { return formatTarget(n.Payload) }},
	{Header: "PROJECT", Value: func(n *notificationv1.Notification) string { return n.ProjectId }},
	{Header: "SCOPE", Value: func(n *notificationv1.Notification) string { return formatScope(n.Scope) }},
	{Header: "READ_AT", Value: func(n *notificationv1.Notification) string { return cmdutil.FormatTime(n.ReadTime) }},
}

// targetKeys are the payload keys that name a resource, most specific screen
// first: a rollout names both its Application and its Release.
var targetKeys = []string{"application_id", "function_id", "database_id", "build_id"}

// formatTarget returns "<kind>/<id>" for the resource the payload is about, or
// "" when it names none. The payload is only a hint (ADR-0102).
func formatTarget(payload string) string {
	var fields map[string]any
	if err := json.Unmarshal([]byte(payload), &fields); err != nil {
		return ""
	}
	for _, key := range targetKeys {
		if id, ok := fields[key].(string); ok && id != "" {
			// The name it had when it happened, where the sender gave one.
			if name, ok := fields["name"].(string); ok && name != "" {
				id = name
			}
			return strings.TrimSuffix(key, "_id") + "/" + id
		}
	}
	return ""
}

func formatScope(s notificationv1.Scope) string {
	return strings.ToLower(strings.TrimPrefix(s.String(), "SCOPE_"))
}

func newListCommand(f *cmdutil.Factory) *cobra.Command {
	var unreadOnly bool
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List your notifications",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.Notification.ListNotifications(cmd.Context(), sdknotification.ListNotificationsFilter{
				UnreadOnly: unreadOnly,
			}), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, notificationColumns)
		},
	}
	cmd.Flags().BoolVar(&unreadOnly, "unread-only", false, "only show unread notifications")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

// newWatchCommand streams notifications as they arrive (WatchNotifications
// only delivers notifications that occur after the stream starts - see
// notification.proto's WatchNotificationsRequest doc, so `watch` never
// shows a backlog; pair it with `list` for that). It reuses
// cmdutil.Print per arrival rather than hand-rolling a separate streaming
// formatter, at the cost of table mode repeating its header on every line -
// an accepted simplification since json/yaml callers (the primary consumers
// of a long-running watch) are unaffected.
// watchReopenDelay keeps `watch` from spinning on a server that ends every
// stream at once.
const watchReopenDelay = time.Second

func newWatchCommand(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "watch",
		Short: "Stream notifications as they arrive",
		Long: "Streams notifications as they arrive. The server ends the stream when the access token expires\n" +
			"(at least every 10 minutes) and it is opened again; one that arrives in between is not printed,\n" +
			"so use `notifications list` when none may be missed.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			// The server ends a stream cleanly when its token expires, so
			// open another one with a fresh token until the user stops it.
			for {
				for n, err := range client.Notification.WatchNotifications(cmd.Context()) {
					if err != nil {
						return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
					}
					if err := cmdutil.PrintStreamItem(cmd, n, notificationColumns); err != nil {
						return err
					}
				}
				select {
				case <-cmd.Context().Done():
					return nil
				case <-time.After(watchReopenDelay):
				}
			}
		},
	}
}

func newMarkReadCommand(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "mark-read <notification-id>",
		Short: "Mark a notification as read",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.Notification.MarkAsRead(cmd.Context(), args[0]); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &notificationv1.MarkAsReadResponse{}, "marked %s as read\n", args[0])
		},
	}
}

func newMarkAllReadCommand(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "mark-all-read",
		Short: "Mark every unread notification as read",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			count, err := client.Notification.MarkAllAsRead(cmd.Context())
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &notificationv1.MarkAllAsReadResponse{MarkedCount: count}, "marked %d notification(s) as read\n", count)
		},
	}
}

func newUnreadCountCommand(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "unread-count",
		Short: "Print your current unread notification count",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			count, err := client.Notification.GetUnreadCount(cmd.Context())
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &notificationv1.GetUnreadCountResponse{UnreadCount: count}, "%d\n", count)
		},
	}
}
