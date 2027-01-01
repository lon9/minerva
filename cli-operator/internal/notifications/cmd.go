// Package notifications implements `minerva-operator notifications ...`
// (notification-service-design.md 7 章): the Operator's own notification
// inbox (list, watch, mark read) and authoring a notification for a chosen
// audience (send).
package notifications

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
	"github.com/lon9/minerva/sdk/go/notificationplatform"
)

const (
	severityPrefix = "SEVERITY_"
	scopePrefix    = "SCOPE_"
)

var notificationColumns = []cmdutil.Column[*notificationv1.Notification]{
	{Header: "ID", Value: func(n *notificationv1.Notification) string { return n.GetNotificationId() }},
	{Header: "EVENT_TYPE", Value: func(n *notificationv1.Notification) string { return n.GetEventType() }},
	{Header: "SOURCE_SERVICE", Value: func(n *notificationv1.Notification) string { return n.GetSourceService() }},
	{Header: "SCOPE", Value: func(n *notificationv1.Notification) string { return enumName(n.GetScope().String(), scopePrefix) }},
	{Header: "SEVERITY", Value: func(n *notificationv1.Notification) string {
		return enumName(n.GetSeverity().String(), severityPrefix)
	}},
	{Header: "OCCURRED_AT", Value: func(n *notificationv1.Notification) string { return cmdutil.FormatTime(n.GetOccurTime()) }},
	{Header: "READ", Value: func(n *notificationv1.Notification) string {
		if n.GetReadTime() == nil {
			return "unread"
		}
		return "read"
	}},
}

// enumName renders e.g. SEVERITY_WARNING as "WARNING".
func enumName(full, prefix string) string {
	return strings.TrimPrefix(full, prefix)
}

// parseEnum maps a user-facing name such as "warning" to its enum value,
// matching against prefix+NAME. "" is the zero (unspecified) value. An unknown
// name is an error naming the valid ones, so a typo never reads as "no match".
func parseEnum(name, prefix string, values map[string]int32) (int32, error) {
	if name == "" {
		return 0, nil
	}
	if v, ok := values[prefix+strings.ToUpper(name)]; ok && v != 0 {
		return v, nil
	}
	valid := make([]string, 0, len(values))
	for n, v := range values {
		if v != 0 {
			valid = append(valid, strings.ToLower(strings.TrimPrefix(n, prefix)))
		}
	}
	sort.Strings(valid)
	return 0, fmt.Errorf("unknown value %q; valid values: %s", name, strings.Join(valid, ", "))
}

func parseSeverity(name string) (notificationv1.Severity, error) {
	v, err := parseEnum(name, severityPrefix, notificationv1.Severity_value)
	return notificationv1.Severity(v), err
}

func parseScope(name string) (notificationv1.Scope, error) {
	v, err := parseEnum(name, scopePrefix, notificationv1.Scope_value)
	return notificationv1.Scope(v), err
}

// NewCommand builds `minerva-operator notifications ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "notifications", Short: "Read, watch and send notifications as an Operator"}
	root.AddCommand(newListCommand(f), newWatchCommand(f), newMarkReadCommand(f), newSendCommand(f))
	return root
}

func newListCommand(f *opfactory.Factory) *cobra.Command {
	var unreadOnly bool
	var minSeverity string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List your notifications, newest first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			sev, err := parseSeverity(minSeverity)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			filter := notificationplatform.ListNotificationsFilter{UnreadOnly: unreadOnly, MinSeverity: sev}
			items, err := cmdutil.Collect(client.NotificationPlatform.ListNotifications(cmd.Context(), filter), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, notificationColumns)
		},
	}
	cmd.Flags().BoolVar(&unreadOnly, "unread-only", false, "only notifications you have not read yet")
	cmd.Flags().StringVar(&minSeverity, "min-severity", "", "only notifications at or above this severity: info, warning or error")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newWatchCommand(f *opfactory.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "watch",
		Short: "Stream notifications as they arrive until interrupted",
		Long:  "Streams only notifications that occur after the command starts. Runs until interrupted (Ctrl-C).",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			for n, err := range client.NotificationPlatform.WatchNotifications(cmd.Context()) {
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				if cmdutil.Structured(cmd) {
					if err := cmdutil.PrintStreamItem(cmd, n, nil); err != nil {
						return err
					}
					continue
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\n", n.GetNotificationId(), enumName(n.GetSeverity().String(), severityPrefix), n.GetEventType())
			}
			return nil
		},
	}
}

func newMarkReadCommand(f *opfactory.Factory) *cobra.Command {
	var notificationID string
	cmd := &cobra.Command{
		Use:   "mark-read",
		Short: "Mark one of your notifications as read",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.NotificationPlatform.MarkAsRead(cmd.Context(), notificationID); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &notificationv1.MarkAsReadResponse{}, "Marked %q as read.\n", notificationID)
		},
	}
	cmd.Flags().StringVar(&notificationID, "notification", "", "notification ID to mark as read (required)")
	cmd.MarkFlagRequired("notification")
	return cmd
}

func newSendCommand(f *opfactory.Factory) *cobra.Command {
	var scope, projectID, principalID, message, severity string
	cmd := &cobra.Command{
		Use:   "send",
		Short: "Send a notification to a chosen audience",
		Long: "Sends a notification exactly like an event from any other service; it cannot be recalled. " +
			"--scope selects the audience: principal (needs --principal), project (needs --project), global or operator.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			sc, err := parseScope(scope)
			if err != nil {
				return err
			}
			sev, err := parseSeverity(severity)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := client.NotificationPlatform.SendNotification(cmd.Context(), &notificationv1.SendNotificationRequest{
				Scope:       sc,
				ProjectId:   projectID,
				PrincipalId: principalID,
				Message:     message,
				Severity:    sev,
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &notificationv1.SendNotificationResponse{NotificationId: id}, "Sent notification %s.\n", id)
		},
	}
	cmd.Flags().StringVar(&scope, "scope", "", "audience: principal, project, global or operator (required)")
	cmd.Flags().StringVar(&projectID, "project", "", "Project to notify (required for --scope project)")
	cmd.Flags().StringVar(&principalID, "principal", "", "principal to notify (required for --scope principal)")
	cmd.Flags().StringVar(&message, "message", "", "short display text, at most 128 bytes (required)")
	cmd.Flags().StringVar(&severity, "severity", "", "info, warning or error (required)")
	cmd.MarkFlagRequired("scope")
	cmd.MarkFlagRequired("message")
	cmd.MarkFlagRequired("severity")
	return cmd
}
