package audit

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
	sdkaudit "github.com/lon9/minerva/sdk/go/audit"
)

// EventColumns is the table layout of an audit event, shared with the Operator CLI.
var EventColumns = []cmdutil.Column[*auditv1.AuditEvent]{
	{Header: "ID", Value: func(e *auditv1.AuditEvent) string { return e.AuditEventId }},
	{Header: "OCCURRED_AT", Value: func(e *auditv1.AuditEvent) string { return cmdutil.FormatTime(e.OccurTime) }},
	{Header: "ACTOR_TYPE", Value: func(e *auditv1.AuditEvent) string { return formatActorType(e.ActorType) }},
	{Header: "ACTOR_ID", Value: func(e *auditv1.AuditEvent) string { return e.ActorId }},
	{Header: "ACTION", Value: func(e *auditv1.AuditEvent) string { return e.Action }},
	{Header: "RESOURCE_TYPE", Value: func(e *auditv1.AuditEvent) string { return e.ResourceType }},
	{Header: "RESOURCE_ID", Value: func(e *auditv1.AuditEvent) string { return e.ResourceId }},
	{Header: "OUTCOME", Value: func(e *auditv1.AuditEvent) string { return formatOutcome(e.Outcome) }},
}

func newListCommand(f *cmdutil.Factory) *cobra.Command {
	var project, start, end, actorID, actorType, action, resourceType, resourceID, outcome string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List audit log events",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			startTime, err := cmdutil.ParseOptionalTimeFlag("--start", start)
			if err != nil {
				return err
			}
			endTime, err := cmdutil.ParseOptionalTimeFlag("--end", end)
			if err != nil {
				return err
			}
			actorTypeVal, err := ParseActorType(actorType)
			if err != nil {
				return err
			}
			outcomeVal, err := ParseOutcome(outcome)
			if err != nil {
				return err
			}

			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.Audit.ListAuditEvents(cmd.Context(), sdkaudit.ListAuditEventsFilter{
				ProjectID:    project,
				Start:        startTime,
				End:          endTime,
				ActorID:      actorID,
				ActorType:    actorTypeVal,
				Action:       action,
				ResourceType: resourceType,
				ResourceID:   resourceID,
				Outcome:      outcomeVal,
			}), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, EventColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&start, "start", "", "only events at/after this time: UTC date or RFC 3339")
	cmd.Flags().StringVar(&end, "end", "", "only events at/before this time: UTC date or RFC 3339")
	cmd.Flags().StringVar(&actorID, "actor-id", "", "filter by actor ID")
	cmd.Flags().StringVar(&actorType, "actor-type", "", "filter by actor type: user, service_account, or operator")
	cmd.Flags().StringVar(&action, "action", "", "filter by action (e.g. iam.rolebindings.create)")
	cmd.Flags().StringVar(&resourceType, "resource-type", "", "filter by resource type")
	cmd.Flags().StringVar(&resourceID, "resource-id", "", "filter by resource ID")
	cmd.Flags().StringVar(&outcome, "outcome", "", "filter by outcome: success, denied, or error")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "get <event-id>",
		Short: "Get an audit log event",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			event, err := client.Audit.GetAuditEvent(cmd.Context(), project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, event, EventColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}
