// Package auditplatform implements `minerva-operator audit ...`: reads of the
// platform-wide audit log (events with no Project), which only an Operator may
// see. Tenant Project events stay in `minerva audit`.
package auditplatform

import (
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/audit"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

// NewCommand builds `minerva-operator audit ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "audit", Short: "Read the platform audit log as an Operator"}
	root.AddCommand(newListCommand(f), newGetCommand(f))
	return root
}

func newListCommand(f *opfactory.Factory) *cobra.Command {
	var start, end, actorID, actorType, action, resourceType, resourceID, outcome string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List platform audit log events",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := buildRequest(start, end, actorType, outcome)
			if err != nil {
				return err
			}
			req.ActorId, req.Action, req.ResourceType, req.ResourceId = actorID, action, resourceType, resourceID

			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.AuditPlatform.ListPlatformAuditEvents(cmd.Context(), req), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, audit.EventColumns)
		},
	}
	cmd.Flags().StringVar(&start, "start", "", "only events at/after this time: UTC date or RFC 3339")
	cmd.Flags().StringVar(&end, "end", "", "only events at/before this time: UTC date or RFC 3339")
	cmd.Flags().StringVar(&actorID, "actor-id", "", "filter by actor ID")
	cmd.Flags().StringVar(&actorType, "actor-type", "", "filter by actor type: user, service_account, or operator")
	cmd.Flags().StringVar(&action, "action", "", "filter by action")
	cmd.Flags().StringVar(&resourceType, "resource-type", "", "filter by resource type")
	cmd.Flags().StringVar(&resourceID, "resource-id", "", "filter by resource ID")
	cmd.Flags().StringVar(&outcome, "outcome", "", "filter by outcome: success, denied, or error")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

// buildRequest parses the flag values that need validation, so a typo fails
// before any RPC.
func buildRequest(start, end, actorType, outcome string) (*auditv1.ListPlatformAuditEventsRequest, error) {
	startTime, err := cmdutil.ParseOptionalTimeFlag("--start", start)
	if err != nil {
		return nil, err
	}
	endTime, err := cmdutil.ParseOptionalTimeFlag("--end", end)
	if err != nil {
		return nil, err
	}
	actorTypeVal, err := audit.ParseActorType(actorType)
	if err != nil {
		return nil, err
	}
	outcomeVal, err := audit.ParseOutcome(outcome)
	if err != nil {
		return nil, err
	}
	req := &auditv1.ListPlatformAuditEventsRequest{ActorType: actorTypeVal, Outcome: outcomeVal}
	if !startTime.IsZero() {
		req.StartTime = timestamppb.New(startTime)
	}
	if !endTime.IsZero() {
		req.EndTime = timestamppb.New(endTime)
	}
	return req, nil
}

func newGetCommand(f *opfactory.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "get <event-id>",
		Short: "Get a platform audit log event",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			event, err := client.AuditPlatform.GetPlatformAuditEvent(cmd.Context(), args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, event, audit.EventColumns)
		},
	}
}
