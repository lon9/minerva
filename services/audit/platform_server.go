package audit

import (
	"context"
	"errors"
	"log/slog"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/auditrepo"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/idfmt"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
	"github.com/lon9/minerva/proto/paas/audit/v1/auditv1connect"
)

// PlatformDeps are the collaborators of PlatformServer.
type PlatformDeps struct {
	Events EventReader
	// InternalProjectID is the platform-scope Project: the only scope this
	// server can read. It is fixed at construction, never taken from a request.
	InternalProjectID string
	// ArchivePolicies lists the Projects that archive. Optional: without it
	// ListArchiveBuckets reports Unimplemented.
	ArchivePolicies ArchivePolicyLister
	Logger          *slog.Logger
}

// ArchivePolicyLister is the part of *auditrepo.RetentionPolicyRepository that
// ListArchiveBuckets needs.
type ArchivePolicyLister interface {
	ListArchiveEnabled(ctx context.Context) ([]auditrepo.RetentionPolicy, error)
}

// PlatformServer implements the Operator-or-trusted-system-service AuditPlatformAdminService
// (audit-log-design.md 3.4節). It serves the platform-scope events of the
// internal Project (logins, Operator management, internal service accounts).
//
// The guard is the is_operator claim (ADR-0049) or the trusted-system-service
// claim, read from the ForwardAuth headers: no IAM call is made. The RPCs take no project_id, so no request can
// reach a tenant's events through this service.
type PlatformServer struct {
	auditv1connect.UnimplementedAuditPlatformAdminServiceHandler
	deps PlatformDeps
}

var _ auditv1connect.AuditPlatformAdminServiceHandler = (*PlatformServer)(nil)

// NewPlatformServer fails without an InternalProjectID (the scope every query
// is pinned to) or an event reader, so a wiring slip stops the process instead
// of surfacing as a nil dereference or an unscoped query.
func NewPlatformServer(deps PlatformDeps) (*PlatformServer, error) {
	if deps.InternalProjectID == "" {
		return nil, errors.New("audit: PlatformDeps.InternalProjectID is required")
	}
	if deps.Events == nil {
		return nil, errors.New("audit: PlatformDeps.Events is required")
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	return &PlatformServer{deps: deps}, nil
}

// requireOperatorOrTrustedSystemService identifies the caller from
// ForwardAuth's headers and admits a Platform Operator or a trusted system
// service, so platform automation can read the trail (ADR-0023: never
// CheckPermission-guarded).
func requireOperatorOrTrustedSystemService(ctx context.Context) error {
	return caller.RequireOperatorOrTrustedSystemServiceFromContext(ctx)
}

// ListPlatformAuditEvents returns one keyset page of the internal Project's
// events, newest first.
func (s *PlatformServer) ListPlatformAuditEvents(ctx context.Context, req *auditv1.ListPlatformAuditEventsRequest) (*auditv1.ListPlatformAuditEventsResponse, error) {
	if err := requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	// Validated only after the operator check, so other callers learn nothing
	// about the input rules.
	filter, err := listFilter(tenantListRequest(s.deps.InternalProjectID, req))
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	page, err := s.deps.Events.List(ctx, filter)
	if err != nil {
		return nil, storeError(ctx, s.deps.Logger, "list platform events", err)
	}
	events := make([]*auditv1.AuditEvent, len(page.Events))
	for i, e := range page.Events {
		// The query is already pinned to the internal Project. Checking every
		// event again keeps a tenant's event off this API even if a store
		// ignored the scope: fail closed instead of serving a mixed page.
		if e.ProjectID != s.deps.InternalProjectID {
			s.deps.Logger.ErrorContext(ctx, "audit: platform list returned an event outside the internal project, refusing the page", "event_id", e.ID)
			return nil, connect.NewError(connect.CodeInternal, "audit: internal error")
		}
		events[i] = eventToProto(e)
	}
	return &auditv1.ListPlatformAuditEventsResponse{
		Events:        events,
		NextPageToken: encodeCursor(page.Next),
	}, nil
}

// GetPlatformAuditEvent returns one event of the internal Project. A tenant's
// event is reported as not found, indistinguishable from a missing one.
func (s *PlatformServer) GetPlatformAuditEvent(ctx context.Context, req *auditv1.GetPlatformAuditEventRequest) (*auditv1.AuditEvent, error) {
	if err := requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	if !idfmt.IsULID(req.GetAuditEventId()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "audit: event_id must be a 26-character ULID")
	}
	event, err := s.deps.Events.Get(ctx, s.deps.InternalProjectID, req.GetAuditEventId())
	if err != nil {
		return nil, storeError(ctx, s.deps.Logger, "get platform event", err)
	}
	// The repository already scopes the lookup to the internal Project.
	// Checking again keeps a tenant's event from ever being served here, even
	// if a store ignored the scope.
	if event.ProjectID != s.deps.InternalProjectID {
		return nil, connect.NewError(connect.CodeNotFound, errEventNotFound.Error()).WithCause(errEventNotFound)
	}
	return eventToProto(event), nil
}

// tenantListRequest restates a platform list request as a ListAuditEventsRequest
// pinned to projectID, so both APIs share one validation of the filter fields.
func tenantListRequest(projectID string, m *auditv1.ListPlatformAuditEventsRequest) *auditv1.ListAuditEventsRequest {
	return &auditv1.ListAuditEventsRequest{
		ProjectId:    projectID,
		StartTime:    m.GetStartTime(),
		EndTime:      m.GetEndTime(),
		ActorId:      m.GetActorId(),
		ActorType:    m.GetActorType(),
		Action:       m.GetAction(),
		ResourceType: m.GetResourceType(),
		ResourceId:   m.GetResourceId(),
		Outcome:      m.GetOutcome(),
		PageSize:     m.GetPageSize(),
		PageToken:    m.GetPageToken(),
	}
}

// ListArchiveBuckets names the Storage bucket each archiving Project writes to,
// so the off-cluster replication job knows what to copy (OPS-03). It returns
// names only: read credentials come from Storage per bucket, so Audit never
// gains the ability to read what it archived (ADR-0051).
func (s *PlatformServer) ListArchiveBuckets(ctx context.Context, req *auditv1.ListArchiveBucketsRequest) (*auditv1.ListArchiveBucketsResponse, error) {
	if err := requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	if s.deps.ArchivePolicies == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "audit: archive bucket listing is not enabled")
	}
	policies, err := s.deps.ArchivePolicies.ListArchiveEnabled(ctx)
	if err != nil {
		return nil, storeError(ctx, s.deps.Logger, "list archive buckets", err)
	}
	buckets := make([]*auditv1.ArchiveBucket, 0, len(policies))
	for _, p := range policies {
		buckets = append(buckets, &auditv1.ArchiveBucket{ProjectId: p.ProjectID, BucketName: p.ArchiveBucket})
	}
	return &auditv1.ListArchiveBucketsResponse{Buckets: buckets}, nil
}
