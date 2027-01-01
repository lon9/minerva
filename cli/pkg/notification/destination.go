package notification

import (
	"context"
	"fmt"
	"io"
	"iter"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
	sdknotification "github.com/lon9/minerva/sdk/go/notification"
)

const (
	stdinFileName      = "-"
	maxWebhookFileSize = 4096
)

var destinationChannels = map[string]notificationv1.DestinationChannel{
	"slack":   notificationv1.DestinationChannel_DESTINATION_CHANNEL_SLACK,
	"discord": notificationv1.DestinationChannel_DESTINATION_CHANNEL_DISCORD,
}

var severities = map[string]notificationv1.Severity{
	"info":    notificationv1.Severity_SEVERITY_INFO,
	"warning": notificationv1.Severity_SEVERITY_WARNING,
	"error":   notificationv1.Severity_SEVERITY_ERROR,
}

func parseDestinationChannel(s string) (notificationv1.DestinationChannel, error) {
	c, ok := destinationChannels[strings.ToLower(s)]
	if !ok {
		return 0, fmt.Errorf("unknown --channel %q (want slack or discord)", s)
	}
	return c, nil
}

func parseSeverity(s string) (notificationv1.Severity, error) {
	v, ok := severities[strings.ToLower(s)]
	if !ok {
		return 0, fmt.Errorf("unknown --min-severity %q (want info, warning or error)", s)
	}
	return v, nil
}

func lowerEnum(s, prefix string) string {
	return strings.ToLower(strings.TrimPrefix(s, prefix))
}

var destinationColumns = []cmdutil.Column[*notificationv1.Destination]{
	{Header: "ID", Value: func(d *notificationv1.Destination) string { return d.DestinationId }},
	{Header: "NAME", Value: func(d *notificationv1.Destination) string { return d.Name }},
	{Header: "CHANNEL", Value: func(d *notificationv1.Destination) string {
		return lowerEnum(d.Channel.String(), "DESTINATION_CHANNEL_")
	}},
	{Header: "WEBHOOK", Value: func(d *notificationv1.Destination) string {
		if d.WebhookFingerprint == "" {
			return d.WebhookHost
		}
		return d.WebhookHost + " (" + d.WebhookFingerprint + ")"
	}},
	{Header: "MIN_SEVERITY", Value: func(d *notificationv1.Destination) string {
		return lowerEnum(d.MinSeverity.String(), "SEVERITY_")
	}},
	{Header: "EVENT_TYPES", Value: func(d *notificationv1.Destination) string {
		if len(d.EventTypePrefixes) == 0 {
			return "(all)"
		}
		return strings.Join(d.EventTypePrefixes, ",")
	}},
	{Header: "ENABLED", Value: func(d *notificationv1.Destination) string { return fmt.Sprint(d.Enabled) }},
	{Header: "DISABLED_REASON", Value: func(d *notificationv1.Destination) string { return d.DisabledReason }},
}

func resolveDestination(ctx context.Context, c *sdknotification.Client, project, ref string) (string, error) {
	return cmdutil.ResolveRef("Destination", ref,
		func() iter.Seq2[*notificationv1.Destination, error] {
			return func(yield func(*notificationv1.Destination, error) bool) {
				items, err := c.ListDestinations(ctx, project)
				if err != nil {
					yield(nil, err)
					return
				}
				for _, d := range items {
					if !yield(d, nil) {
						return
					}
				}
			}
		},
		(*notificationv1.Destination).GetDestinationId, (*notificationv1.Destination).GetName)
}

// readWebhookURL reads the write-only webhook URL from a file, or from stdin
// for "-". It is never taken from a flag value so it stays out of shell history
// and the process list.
func readWebhookURL(f *cmdutil.Factory, path string) (string, error) {
	var r io.Reader
	if path == stdinFileName {
		r = f.IOStreams.In
	} else {
		file, err := os.Open(path)
		if err != nil {
			return "", fmt.Errorf("read webhook URL file: %w", err)
		}
		defer file.Close()
		r = file
	}
	data, err := io.ReadAll(io.LimitReader(r, maxWebhookFileSize+1))
	if err != nil {
		return "", fmt.Errorf("read webhook URL %q: %w", path, err)
	}
	if len(data) > maxWebhookFileSize {
		return "", fmt.Errorf("webhook URL %q is larger than %d bytes", path, maxWebhookFileSize)
	}
	url := strings.TrimSpace(string(data))
	if url == "" {
		return "", fmt.Errorf("webhook URL %q is empty", path)
	}
	return url, nil
}

func newDestinationsCommand(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "destinations",
		Short: "Send a Project's notifications to Slack or Discord",
	}
	cmd.AddCommand(
		newDestinationsCreateCommand(f),
		newDestinationsListCommand(f),
		newDestinationsGetCommand(f),
		newDestinationsUpdateCommand(f),
		newDestinationsDeleteCommand(f),
		newDestinationsTestCommand(f),
	)
	return cmd
}

func printDestinations(cmd *cobra.Command, items []*notificationv1.Destination) error {
	return cmdutil.PrintOutput(cmd, items, destinationColumns)
}

func newDestinationsCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, channel, webhookFile, minSeverity string
	var prefixes []string
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Register a Slack or Discord destination",
		Long: "Register a Slack or Discord incoming-webhook destination for the Project's notifications.\n" +
			"The webhook URL is a secret: it is read from --webhook-url-file (- for stdin), is never\n" +
			"shown again, and is not checked on registration; run `destinations test` to verify it.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ch, err := parseDestinationChannel(channel)
			if err != nil {
				return err
			}
			sev, err := parseSeverity(minSeverity)
			if err != nil {
				return err
			}
			url, err := readWebhookURL(f, webhookFile)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			d, err := client.Notification.CreateDestination(cmd.Context(), &notificationv1.CreateDestinationRequest{
				ProjectId: project, Channel: ch, Name: args[0], WebhookUrl: url,
				EventTypePrefixes: prefixes, MinSeverity: sev,
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, d, destinationColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&channel, "channel", "", "slack or discord")
	_ = cmd.MarkFlagRequired("channel")
	cmd.Flags().StringVar(&webhookFile, "webhook-url-file", "", "file holding the incoming-webhook URL, or - to read it from stdin")
	_ = cmd.MarkFlagRequired("webhook-url-file")
	cmd.Flags().StringArrayVar(&prefixes, "event-type-prefix", nil, "only send events whose type starts with this (repeatable; default: all)")
	cmd.Flags().StringVar(&minSeverity, "min-severity", "info", "lowest severity to send: info, warning or error")
	return cmd
}

func newDestinationsListCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List a Project's destinations",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := client.Notification.ListDestinations(cmd.Context(), project)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printDestinations(cmd, items)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}

func newDestinationsGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "get <name-or-id>",
		Short: "Show a destination",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveDestination(cmd.Context(), client.Notification, project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			d, err := client.Notification.GetDestination(cmd.Context(), project, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, d, destinationColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}

func newDestinationsUpdateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, name, webhookFile, minSeverity string
	var prefixes []string
	var clearPrefixes, enable, disable bool
	cmd := &cobra.Command{
		Use:   "update <name-or-id>",
		Short: "Change a destination",
		Long: "Change a destination. Only the flags given are changed. --enable also clears the\n" +
			"disabled reason and the failure count of a destination that was switched off\n" +
			"after repeated delivery failures; replace a dead webhook with --webhook-url-file first.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if enable && disable {
				return fmt.Errorf("--enable and --disable are mutually exclusive")
			}
			if clearPrefixes && len(prefixes) > 0 {
				return fmt.Errorf("--clear-event-type-prefixes and --event-type-prefix are mutually exclusive")
			}
			resource := &notificationv1.Destination{}
			var paths []string
			if cmd.Flags().Changed("name") {
				resource.Name = name
				paths = append(paths, "name")
			}
			if cmd.Flags().Changed("webhook-url-file") {
				url, err := readWebhookURL(f, webhookFile)
				if err != nil {
					return err
				}
				resource.WebhookUrl = url
				paths = append(paths, "webhook_url")
			}
			if cmd.Flags().Changed("min-severity") {
				sev, err := parseSeverity(minSeverity)
				if err != nil {
					return err
				}
				resource.MinSeverity = sev
				paths = append(paths, "min_severity")
			}
			if clearPrefixes || len(prefixes) > 0 {
				resource.EventTypePrefixes = prefixes
				paths = append(paths, "event_type_prefixes")
			}
			if enable || disable {
				resource.Enabled = enable
				paths = append(paths, "enabled")
			}
			changed := len(paths) > 0
			req := &notificationv1.UpdateDestinationRequest{
				ProjectId: project, Resource: resource, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
			}
			if !changed {
				return fmt.Errorf("nothing to update: give --name, --webhook-url-file, --min-severity, --event-type-prefix, --clear-event-type-prefixes, --enable or --disable")
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			req.DestinationId, err = resolveDestination(cmd.Context(), client.Notification, project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			var d *notificationv1.Destination
			err = cmdutil.RetryOnStale(cmd.Context(), func() error {
				current, err := client.Notification.GetDestination(cmd.Context(), project, req.DestinationId)
				if err != nil {
					return err
				}
				resource.Etag = current.GetEtag()
				d, err = client.Notification.UpdateDestination(cmd.Context(), req)
				return err
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, d, destinationColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&name, "name", "", "new name")
	cmd.Flags().StringVar(&webhookFile, "webhook-url-file", "", "file holding the replacement webhook URL, or - for stdin")
	cmd.Flags().StringVar(&minSeverity, "min-severity", "", "lowest severity to send: info, warning or error")
	cmd.Flags().StringArrayVar(&prefixes, "event-type-prefix", nil, "replace the event type filter with these prefixes (repeatable)")
	cmd.Flags().BoolVar(&clearPrefixes, "clear-event-type-prefixes", false, "send every event type again")
	cmd.Flags().BoolVar(&enable, "enable", false, "switch the destination on")
	cmd.Flags().BoolVar(&disable, "disable", false, "switch the destination off")
	return cmd
}

func newDestinationsDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <name-or-id>",
		Short: "Delete a destination",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveDestination(cmd.Context(), client.Notification, project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes,
				fmt.Sprintf("Delete destination %q? Notifications stop being sent there.", args[0]))
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(out, "Aborted.")
				return nil
			}
			if err := client.Notification.DeleteDestination(cmd.Context(), project, id); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &notificationv1.DeleteDestinationResponse{}, "Deleted destination %s.\n", args[0])
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

func newDestinationsTestCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "test <name-or-id>",
		Short: "Send one test message to a destination",
		Long:  "Send one test message and report what the destination answered. Exits non-zero when it was not delivered.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveDestination(cmd.Context(), client.Notification, project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			res, err := client.Notification.TestDestination(cmd.Context(), project, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if !res.Delivered {
				return fmt.Errorf("test message to %s was not delivered (HTTP status %d): %s", args[0], res.HttpStatus, res.Error)
			}
			return cmdutil.PrintResult(cmd, res, "Delivered to %s (HTTP status %d).\n", args[0], res.HttpStatus)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}
