package notification

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/notificationrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/permcheck"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// platformAuditProjectID is the internal Project's fixed id, under which
// platform-scope audit events are recorded (auditlog.Event.ProjectID).
const platformAuditProjectID = "00000000-0000-0000-0000-000000000000"

// Audit actions for destination operations (ADR-0135 Decision 8).
const (
	auditActionDestinationCreate = "notification.destinations.create"
	auditActionDestinationUpdate = "notification.destinations.update"
	auditActionDestinationDelete = "notification.destinations.delete"
	auditActionDestinationTest   = "notification.destinations.test"
	auditResourceDestination     = "notification_destination"
)

// DestinationDeps are what the destination RPCs need beyond QueryDeps.
type DestinationDeps struct {
	Service *DestinationService
	// Authz guards the tenant RPCs (not the Operator-only platform ones).
	Authz permcheck.Checker
	// Audit records successful writes. Nil records nothing.
	Audit auditlog.Recorder
}

func (s *QueryServer) destinations() (*DestinationDeps, error) {
	d := s.deps.Destinations
	if d == nil || d.Service == nil || d.Authz == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "notification: destinations are not enabled on this server")
	}
	return d, nil
}

// requireDestinationPermission denies unless the caller holds key on projectID
// (the request's own project, checked before any id is looked at).
func (s *QueryServer) requireDestinationPermission(ctx context.Context, d *DestinationDeps, projectID, key string) error {
	if projectID == "" {
		return connect.NewError(connect.CodeInvalidArgument, "notification: project_id is required")
	}
	return permcheck.Require(ctx, s.deps.Logger, d.Authz, "notification", projectID, key, permcheck.WithDeniedAudit(d.Audit))
}

// CreateDestination registers a webhook destination for a Project.
func (s *QueryServer) CreateDestination(ctx context.Context, req *notificationv1.CreateDestinationRequest) (*notificationv1.CreateDestinationResponse, error) {
	d, err := s.destinations()
	if err != nil {
		return nil, err
	}
	pid := req.GetProjectId()
	if err := s.requireDestinationPermission(ctx, d, pid, PermissionDestinationsCreate); err != nil {
		return nil, err
	}
	return s.createDestination(ctx, req, d, destinationTarget{Scope: scopeProject, ProjectID: pid}, pid)
}

func (s *QueryServer) createDestination(ctx context.Context, req *notificationv1.CreateDestinationRequest, d *DestinationDeps, t destinationTarget, auditProject string) (*notificationv1.CreateDestinationResponse, error) {
	actor, err := caller.PrincipalIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	m := req
	out, err := d.Service.Create(ctx, t, CreateDestinationInput{
		Channel: channelName(m.GetChannel()), Name: m.GetName(), WebhookURL: m.GetWebhookUrl(),
		EventTypePrefixes: m.GetEventTypePrefixes(), MinSeverity: severityName(m.GetMinSeverity()),
	}, actor)
	if err != nil {
		return nil, s.destinationError(ctx, "create destination", err)
	}
	recordDestinationAudit(ctx, d, auditProject, auditActionDestinationCreate, out)
	return &notificationv1.CreateDestinationResponse{Destination: destinationToProto(out)}, nil
}

// ListDestinations lists a Project's destinations.
func (s *QueryServer) ListDestinations(ctx context.Context, req *notificationv1.ListDestinationsRequest) (*notificationv1.ListDestinationsResponse, error) {
	d, err := s.destinations()
	if err != nil {
		return nil, err
	}
	pid := req.GetProjectId()
	if err := s.requireDestinationPermission(ctx, d, pid, PermissionDestinationsRead); err != nil {
		return nil, err
	}
	return s.listDestinations(ctx, d, destinationTarget{Scope: scopeProject, ProjectID: pid})
}

func (s *QueryServer) listDestinations(ctx context.Context, d *DestinationDeps, t destinationTarget) (*notificationv1.ListDestinationsResponse, error) {
	rows, err := d.Service.List(ctx, t)
	if err != nil {
		return nil, s.destinationError(ctx, "list destinations", err)
	}
	out := make([]*notificationv1.Destination, len(rows))
	for i, r := range rows {
		out[i] = destinationToProto(r)
	}
	return &notificationv1.ListDestinationsResponse{Destinations: out}, nil
}

// GetDestination returns one Project destination.
func (s *QueryServer) GetDestination(ctx context.Context, req *notificationv1.GetDestinationRequest) (*notificationv1.GetDestinationResponse, error) {
	d, err := s.destinations()
	if err != nil {
		return nil, err
	}
	pid := req.GetProjectId()
	if err := s.requireDestinationPermission(ctx, d, pid, PermissionDestinationsRead); err != nil {
		return nil, err
	}
	return s.getDestination(ctx, d, destinationTarget{Scope: scopeProject, ProjectID: pid}, req.GetDestinationId())
}

func (s *QueryServer) getDestination(ctx context.Context, d *DestinationDeps, t destinationTarget, id string) (*notificationv1.GetDestinationResponse, error) {
	out, err := d.Service.Get(ctx, t, id)
	if err != nil {
		return nil, s.destinationError(ctx, "get destination", err)
	}
	return &notificationv1.GetDestinationResponse{Destination: destinationToProto(out)}, nil
}

// UpdateDestination changes a Project destination (name, filters, URL, enabled).
func (s *QueryServer) UpdateDestination(ctx context.Context, req *notificationv1.UpdateDestinationRequest) (*notificationv1.UpdateDestinationResponse, error) {
	d, err := s.destinations()
	if err != nil {
		return nil, err
	}
	pid := req.GetProjectId()
	if err := s.requireDestinationPermission(ctx, d, pid, PermissionDestinationsUpdate); err != nil {
		return nil, err
	}
	return s.updateDestination(ctx, req, d, destinationTarget{Scope: scopeProject, ProjectID: pid}, pid)
}

func (s *QueryServer) updateDestination(ctx context.Context, req *notificationv1.UpdateDestinationRequest, d *DestinationDeps, t destinationTarget, auditProject string) (*notificationv1.UpdateDestinationResponse, error) {
	m := req
	in, err := updateInputFromMask(m.GetResource(), m.GetUpdateMask())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	in.ETag = m.GetResource().GetEtag()
	out, err := d.Service.Update(ctx, t, m.GetDestinationId(), in)
	if err != nil {
		return nil, s.destinationError(ctx, "update destination", err)
	}
	recordDestinationAudit(ctx, d, auditProject, auditActionDestinationUpdate, out)
	return &notificationv1.UpdateDestinationResponse{Destination: destinationToProto(out)}, nil
}

// updateInputFromMask reads the fields update_mask names from resource. Only
// name, webhook_url, event_type_prefixes, min_severity and enabled can be
// changed; a field not named stays as it is.
func updateInputFromMask(resource *notificationv1.Destination, mask *fieldmaskpb.FieldMask) (UpdateDestinationInput, error) {
	var in UpdateDestinationInput
	if resource == nil {
		resource = &notificationv1.Destination{}
	}
	paths, err := fieldmask.Resolve(resource, mask)
	if err != nil {
		return in, err
	}
	for _, path := range paths {
		switch path {
		case "name":
			in.Name = &resource.Name
		case "webhook_url":
			in.WebhookURL = &resource.WebhookUrl
		case "event_type_prefixes":
			prefixes := resource.GetEventTypePrefixes()
			in.EventTypePrefixes = &prefixes
		case "min_severity":
			severity := severityName(resource.GetMinSeverity())
			in.MinSeverity = &severity
		case "enabled":
			in.Enabled = &resource.Enabled
		default:
			return in, fmt.Errorf("%w: only name, webhook_url, event_type_prefixes, min_severity and enabled can be updated, got %q", fieldmask.ErrInvalidMask, path)
		}
	}
	return in, nil
}

// DeleteDestination removes a Project destination.
func (s *QueryServer) DeleteDestination(ctx context.Context, req *notificationv1.DeleteDestinationRequest) (*notificationv1.DeleteDestinationResponse, error) {
	d, err := s.destinations()
	if err != nil {
		return nil, err
	}
	pid := req.GetProjectId()
	if err := s.requireDestinationPermission(ctx, d, pid, PermissionDestinationsDelete); err != nil {
		return nil, err
	}
	return s.deleteDestination(ctx, req, d, destinationTarget{Scope: scopeProject, ProjectID: pid}, pid)
}

func (s *QueryServer) deleteDestination(ctx context.Context, req *notificationv1.DeleteDestinationRequest, d *DestinationDeps, t destinationTarget, auditProject string) (*notificationv1.DeleteDestinationResponse, error) {
	id := req.GetDestinationId()
	existing, err := d.Service.Get(ctx, t, id)
	if err == nil {
		err = d.Service.Delete(ctx, t, id)
	}
	if err != nil {
		return nil, s.destinationError(ctx, "delete destination", err)
	}
	recordDestinationAudit(ctx, d, auditProject, auditActionDestinationDelete, existing)
	return &notificationv1.DeleteDestinationResponse{}, nil
}

// TestDestination sends one test message to a Project destination.
func (s *QueryServer) TestDestination(ctx context.Context, req *notificationv1.TestDestinationRequest) (*notificationv1.TestDestinationResponse, error) {
	d, err := s.destinations()
	if err != nil {
		return nil, err
	}
	pid := req.GetProjectId()
	if err := s.requireDestinationPermission(ctx, d, pid, PermissionDestinationsUpdate); err != nil {
		return nil, err
	}
	return s.testDestination(ctx, req, d, destinationTarget{Scope: scopeProject, ProjectID: pid}, pid)
}

func (s *QueryServer) testDestination(ctx context.Context, req *notificationv1.TestDestinationRequest, d *DestinationDeps, t destinationTarget, auditProject string) (*notificationv1.TestDestinationResponse, error) {
	id := req.GetDestinationId()
	res, err := d.Service.Test(ctx, t, id)
	if err != nil {
		return nil, s.destinationError(ctx, "test destination", err)
	}
	if row, getErr := d.Service.Get(ctx, t, id); getErr == nil {
		recordDestinationAudit(ctx, d, auditProject, auditActionDestinationTest, row)
	}
	return &notificationv1.TestDestinationResponse{HttpStatus: int32(res.HTTPStatus), Delivered: res.Delivered, Error: res.Error}, nil
}

// destinationError maps the service's errors to Connect codes. The messages of
// the sentinel errors never contain the webhook URL.
func (s *QueryServer) destinationError(ctx context.Context, op string, err error) error {
	switch {
	case errors.Is(err, etag.ErrMismatch):
		return connect.NewError(connect.CodeAborted, err.Error()).WithCause(err)
	case errors.Is(err, etag.ErrRequired), errors.Is(err, ErrInvalidDestination):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, ErrDestinationNotFound):
		return connect.NewError(connect.CodeNotFound, ErrDestinationNotFound.Error()).WithCause(ErrDestinationNotFound)
	case errors.Is(err, ErrDestinationNameTaken):
		return connect.NewError(connect.CodeAlreadyExists, ErrDestinationNameTaken.Error()).WithCause(ErrDestinationNameTaken)
	}
	return s.storeError(ctx, op, err)
}

// recordDestinationAudit records one successful operation. The metadata holds the
// channel, host and fingerprint only, never the webhook URL.
func recordDestinationAudit(ctx context.Context, d *DestinationDeps, projectID, action string, row notificationrepo.Destination) {
	if d.Audit == nil {
		return
	}
	c, err := caller.FromContext(ctx)
	if err != nil {
		return
	}
	actorType := auditcaller.ActorType(c)
	d.Audit.Record(ctx, auditlog.Event{
		ProjectID: projectID, ActorType: actorType, ActorID: c.Principal.ID,
		Action: action, ResourceType: auditResourceDestination, ResourceID: row.ID,
		Outcome: auditlog.OutcomeSuccess,
		Metadata: auditlog.MetadataWithClientID(
			`{"channel":"`+row.Channel+`","host":"`+row.WebhookHost+`","fingerprint":"`+row.WebhookFingerprint+`"}`, c.ClientID),
	})
}

func channelName(c notificationv1.DestinationChannel) string {
	switch c {
	case notificationv1.DestinationChannel_DESTINATION_CHANNEL_SLACK:
		return channelSlack
	case notificationv1.DestinationChannel_DESTINATION_CHANNEL_DISCORD:
		return channelDiscord
	}
	return ""
}

func channelFromName(name string) notificationv1.DestinationChannel {
	switch name {
	case channelSlack:
		return notificationv1.DestinationChannel_DESTINATION_CHANNEL_SLACK
	case channelDiscord:
		return notificationv1.DestinationChannel_DESTINATION_CHANNEL_DISCORD
	}
	return notificationv1.DestinationChannel_DESTINATION_CHANNEL_UNSPECIFIED
}

func destinationToProto(d notificationrepo.Destination) *notificationv1.Destination {
	scope := notificationv1.DestinationScope_DESTINATION_SCOPE_PLATFORM
	project := ""
	if d.Scope == scopeProject {
		scope = notificationv1.DestinationScope_DESTINATION_SCOPE_PROJECT
		if d.ProjectID != nil {
			project = *d.ProjectID
		}
	}
	return &notificationv1.Destination{
		DestinationId: d.ID, Scope: scope, ProjectId: project,
		Channel: channelFromName(d.Channel), Name: d.Name,
		WebhookHost: d.WebhookHost, WebhookFingerprint: d.WebhookFingerprint,
		EventTypePrefixes: d.EventTypePrefixes, MinSeverity: severityFromName(d.MinSeverity),
		Enabled: d.Enabled, DisabledReason: d.DisabledReason, CreatedBy: d.CreatedBy,
		CreateTime: timestamppb.New(d.CreateTime), Etag: destinationETag(d),
		UpdateTime: timestamppb.New(d.UpdateTime),
	}
}
