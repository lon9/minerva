package audit

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/db/auditrepo"
	"github.com/lon9/minerva/pkg/auditarchive"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/permcheck"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
	"github.com/lon9/minerva/proto/paas/audit/v1/auditv1connect"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// EventReader is the read side of auditchrepo.EventRepository.
type EventReader interface {
	List(ctx context.Context, f auditchrepo.ListFilter) (auditchrepo.Page, error)
	Get(ctx context.Context, projectID, id string) (auditchrepo.Event, error)
}

// PermissionChecker is the CheckPermission call of pkg/authz.Client (dialed
// against the local Node Agent, falling back to IAM Authz directly - ADR-0012).
type PermissionChecker interface {
	CheckPermission(ctx context.Context, in *iamv1.CheckPermissionRequest, opts ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error)
}

// PolicyStore is the retention-policy side of the metadata store.
// *auditrepo.RetentionPolicyRepository satisfies it.
type PolicyStore interface {
	PolicyReader
	Upsert(ctx context.Context, policy, expected auditrepo.RetentionPolicy) (auditrepo.RetentionPolicy, error)
}

// Errors a BucketVerifier returns for the two ways an archive bucket can be
// unusable; any other error means Storage could not be asked.
var (
	ErrArchiveBucketNotFound = errors.New("audit: archive bucket does not exist in the project")
	ErrStorageNotEnabled     = errors.New("audit: storage service is not enabled for the project")
)

// BucketStatus is what a BucketVerifier learned about a usable bucket.
type BucketStatus struct {
	// VersioningEnabled is false when an overwrite of an archived object would
	// not keep the earlier version (ADR-0065).
	VersioningEnabled bool
}

// BucketVerifier confirms that bucket exists in projectID's Storage Service
// (audit-log-design.md 4.5節). It returns ErrArchiveBucketNotFound or
// ErrStorageNotEnabled when the bucket is unusable.
type BucketVerifier interface {
	VerifyBucket(ctx context.Context, projectID, bucket string) (BucketStatus, error)
}

// QueryDeps are the collaborators of QueryServer. Buckets may be nil in a
// deployment that cannot reach Storage; enabling archive is then refused.
type QueryDeps struct {
	Events   EventReader
	Policies PolicyStore
	Authz    PermissionChecker
	Buckets  BucketVerifier
	// ArchiveKeys are the public keys that verify archive manifests, served by
	// GetArchiveSigningKeys: the current key and any retired ones. Empty in a
	// deployment that does not archive.
	ArchiveKeys []auditarchive.PublicKey
	// Audit records this service's own operations (a retention policy change).
	// Nil discards them, so a deployment without the Audit Log Service's own
	// writer runs unchanged.
	Audit  auditlog.Recorder
	Logger *slog.Logger
}

// QueryServer implements the tenant-facing AuditService (audit-log-design.md
// 3.2節, 5章). Every RPC authorizes the caller against the target project
// before touching a store.
type QueryServer struct {
	auditv1connect.UnimplementedAuditServiceHandler
	deps QueryDeps
}

var _ auditv1connect.AuditServiceHandler = (*QueryServer)(nil)

// NewQueryServer fails without a PolicyStore: the retention RPCs would
// dereference nil on the first call otherwise.
func NewQueryServer(deps QueryDeps) (*QueryServer, error) {
	if deps.Policies == nil {
		return nil, errors.New("audit: QueryDeps.Policies is required")
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.Audit == nil {
		deps.Audit = auditlog.Discard
	}
	return &QueryServer{deps: deps}, nil
}

// requirePermission authorizes the caller of req for permissionKey on
// projectID. The caller comes from Traefik's ForwardAuth headers, never from a
// request field. Any CheckPermission error, an unreachable IAM Authz included,
// is a deny (fail-closed, design doc 6.6); its detail is logged, not returned.
//
// A refusal is recorded as a denied event in the target Project's trail by the
// shared guard (ADR-0133).
func (s *QueryServer) requirePermission(ctx context.Context, projectID, permissionKey string) error {
	return s.require(ctx, projectID, permissionKey, permcheck.WithDeniedAudit(s.deps.Audit))
}

// requirePermissionUnaudited is requirePermission for a caller that records
// its own refusal under a more specific action (UpdateRetentionPolicy), so the
// guard does not record the same refusal twice.
func (s *QueryServer) requirePermissionUnaudited(ctx context.Context, projectID, permissionKey string) error {
	return s.require(ctx, projectID, permissionKey)
}

func (s *QueryServer) require(ctx context.Context, projectID, permissionKey string, opts ...permcheck.Option) error {
	if projectID == "" {
		return connect.NewError(connect.CodeInvalidArgument, "audit: project_id is required")
	}
	return permcheck.Require(ctx, s.deps.Logger, s.deps.Authz, "audit", projectID, permissionKey, opts...)
}

// GetArchiveSigningKeys returns the public keys that verify the manifests the
// archive signs (ADR-0044). The keys are not secret, but the call is authorized
// like the other reads, so the API stays project-scoped. Served beside the copy
// in the bucket so a tenant can check the two against each other.
func (s *QueryServer) GetArchiveSigningKeys(ctx context.Context, req *auditv1.GetArchiveSigningKeysRequest) (*auditv1.GetArchiveSigningKeysResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionAuditRead); err != nil {
		return nil, err
	}
	keys := make([]*auditv1.ArchiveSigningKey, len(s.deps.ArchiveKeys))
	for i, k := range s.deps.ArchiveKeys {
		keys[i] = &auditv1.ArchiveSigningKey{KeyId: k.KeyID, PublicKeyPem: string(k.PEM)}
	}
	return &auditv1.GetArchiveSigningKeysResponse{Keys: keys}, nil
}

// ListAuditEvents returns one keyset page of a project's events, newest first.
func (s *QueryServer) ListAuditEvents(ctx context.Context, req *auditv1.ListAuditEventsRequest) (*auditv1.ListAuditEventsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionAuditRead); err != nil {
		return nil, err
	}
	// Validated only after authorizing, so a caller without access learns
	// nothing about the input rules.
	filter, err := listFilter(req)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	page, err := s.deps.Events.List(ctx, filter)
	if err != nil {
		return nil, s.storeError(ctx, "list events", err)
	}
	events := make([]*auditv1.AuditEvent, len(page.Events))
	for i, e := range page.Events {
		events[i] = eventToProto(e)
	}
	return &auditv1.ListAuditEventsResponse{
		Events:        events,
		NextPageToken: encodeCursor(page.Next),
	}, nil
}

// GetAuditEvent returns one event of the requested project. An event of any
// other project is reported as not found, indistinguishable from a missing one.
func (s *QueryServer) GetAuditEvent(ctx context.Context, req *auditv1.GetAuditEventRequest) (*auditv1.AuditEvent, error) {
	projectID := req.GetProjectId()
	if err := s.requirePermission(ctx, projectID, PermissionAuditRead); err != nil {
		return nil, err
	}
	if !idfmt.IsULID(req.GetAuditEventId()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "audit: event_id must be a 26-character ULID")
	}
	event, err := s.deps.Events.Get(ctx, projectID, req.GetAuditEventId())
	if err != nil {
		return nil, s.storeError(ctx, "get event", err)
	}
	// The repository already scopes the lookup to the project. Checking again
	// keeps the caller's permission, which covers only projectID, from ever
	// being applied to another project's event.
	if event.ProjectID != projectID {
		return nil, connect.NewError(connect.CodeNotFound, errEventNotFound.Error()).WithCause(errEventNotFound)
	}
	return eventToProto(event), nil
}

var errEventNotFound = errors.New("audit: event not found")

// listFilter validates the request's optional fields and turns them into a
// repository filter. Unset fields do not filter; a set but unknown enum value
// is an error rather than silently matching everything.
func listFilter(m *auditv1.ListAuditEventsRequest) (auditchrepo.ListFilter, error) {
	f := auditchrepo.ListFilter{
		ProjectID:    m.GetProjectId(),
		ActorID:      m.GetActorId(),
		Action:       m.GetAction(),
		ResourceType: m.GetResourceType(),
		ResourceID:   m.GetResourceId(),
		PageSize:     int(m.GetPageSize()),
	}
	if m.GetPageSize() < 0 {
		return f, errors.New("audit: page_size must not be negative")
	}
	if t := m.GetActorType(); t != auditv1.ActorType_ACTOR_TYPE_UNSPECIFIED {
		if !knownActorType(t) {
			return f, fmt.Errorf("audit: unknown actor_type %d", t)
		}
		f.ActorType = actorTypeName(t)
	}
	if o := m.GetOutcome(); o != auditv1.Outcome_OUTCOME_UNSPECIFIED {
		if !knownOutcome(o) {
			return f, fmt.Errorf("audit: unknown outcome %d", o)
		}
		f.Outcome = outcomeName(o)
	}
	if ts := m.GetStartTime(); ts != nil {
		if err := ts.CheckValid(); err != nil {
			return f, errors.New("audit: invalid from timestamp")
		}
		f.From = ts.AsTime()
	}
	if ts := m.GetEndTime(); ts != nil {
		if err := ts.CheckValid(); err != nil {
			return f, errors.New("audit: invalid to timestamp")
		}
		f.To = ts.AsTime()
	}
	if !f.From.IsZero() && !f.To.IsZero() && f.From.After(f.To) {
		return f, errors.New("audit: from must not be after to")
	}
	cursor, err := decodeCursor(m.GetPageToken())
	if err != nil {
		return f, err
	}
	f.Cursor = cursor
	return f, nil
}

// storeError maps a repository failure to a Connect status. Store details
// (addresses, SQL) go to the server log only.
func (s *QueryServer) storeError(ctx context.Context, op string, err error) error {
	return storeError(ctx, s.deps.Logger, op, err)
}

// storeError is shared with PlatformServer: both serve the same event store
// and must map its failures identically.
func storeError(ctx context.Context, logger *slog.Logger, op string, err error) error {
	switch {
	case errors.Is(err, auditchrepo.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, errEventNotFound.Error()).WithCause(errEventNotFound)
	case errors.Is(err, auditchrepo.ErrInvalidCursor):
		return connect.NewError(connect.CodeInvalidArgument, errInvalidPageToken.Error()).WithCause(errInvalidPageToken)
	case errors.Is(err, context.Canceled):
		return connect.NewError(connect.CodeCanceled, "audit: request canceled")
	case errors.Is(err, context.DeadlineExceeded):
		return connect.NewError(connect.CodeDeadlineExceeded, "audit: request timed out")
	}
	logger.ErrorContext(ctx, "audit: store error", "op", op, "error", err)
	return connect.NewError(connect.CodeInternal, "audit: internal error")
}

func eventToProto(e auditchrepo.Event) *auditv1.AuditEvent {
	return &auditv1.AuditEvent{
		AuditEventId:  e.ID,
		ProjectId:     e.ProjectID,
		OccurTime:     timestamppb.New(e.OccurredAt),
		RecordTime:    timestamppb.New(e.RecordedAt),
		ActorType:     actorTypeFromName(e.ActorType),
		ActorId:       e.ActorID,
		Action:        e.Action,
		ResourceType:  e.ResourceType,
		ResourceId:    e.ResourceID,
		Outcome:       outcomeFromName(e.Outcome),
		SourceService: e.SourceService,
		TraceId:       e.TraceID,
		RequestId:     e.RequestID,
		Metadata:      e.Metadata,
	}
}

func actorTypeFromName(name string) auditv1.ActorType {
	for _, t := range []auditv1.ActorType{
		auditv1.ActorType_ACTOR_TYPE_USER,
		auditv1.ActorType_ACTOR_TYPE_SERVICE_ACCOUNT,
		auditv1.ActorType_ACTOR_TYPE_OPERATOR,
	} {
		if actorTypeName(t) == name {
			return t
		}
	}
	return auditv1.ActorType_ACTOR_TYPE_UNSPECIFIED
}

func outcomeFromName(name string) auditv1.Outcome {
	for _, o := range []auditv1.Outcome{
		auditv1.Outcome_OUTCOME_SUCCESS,
		auditv1.Outcome_OUTCOME_DENIED,
		auditv1.Outcome_OUTCOME_ERROR,
	} {
		if outcomeName(o) == name {
			return o
		}
	}
	return auditv1.Outcome_OUTCOME_UNSPECIFIED
}
