package organization

import (
	"context"
	"errors"
	"log/slog"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/organizationrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/rbac"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	"github.com/lon9/minerva/proto/paas/organization/v1/organizationv1connect"
)

// orgService is the subset of *Service the Connect handler needs for
// Organization RPCs.
type orgService interface {
	CreateOrganization(ctx context.Context, name, createdBy, requestID string) (organizationrepo.Organization, error)
	GetOrganization(ctx context.Context, id, callerID string) (organizationrepo.Organization, error)
	ListOrganizations(ctx context.Context, callerID string, pageSize int, pageToken string) ([]organizationrepo.Organization, string, error)
}

// memberService is the subset of *MemberService the Connect handler needs
// for membership RPCs.
type memberService interface {
	AddMember(ctx context.Context, organizationID, callerID, principalID, role string) (organizationrepo.Member, error)
	RemoveMember(ctx context.Context, organizationID, callerID, principalID string) error
	ListMembers(ctx context.Context, organizationID, callerID string, pageSize int, pageToken string) ([]organizationrepo.Member, string, error)
}

// Server implements organizationv1connect.OrganizationServiceHandler by
// translating proto requests/responses to/from *Service/*MemberService
// (single-process design, organization-service-design.md 2章). Unlike every
// other service's Connect handler in this repository, Server holds no
// permissionChecker: design doc 3.1節's authorization is entirely
// organization_members-based and lives in Service/MemberService themselves
// (ADR-0058).
type Server struct {
	organizations orgService
	members       memberService

	audit         auditlog.Recorder
	notifications platformevents.Recorder
	// internalProjectID scopes this Server's audit events (see audit.go's
	// recordEvent): Organization has no tenant project of its own, so every
	// event is recorded under this fixed platform-scope Project instead.
	internalProjectID string

	// logger receives the detail of errors connectError does not recognise.
	logger *slog.Logger
}

// Server must implement the full generated Connect handler interface - this
// compile-time assertion catches a missing/mismatched RPC method
// immediately rather than only at wiring time in cmd/organization-admin.
var _ organizationv1connect.OrganizationServiceHandler = (*Server)(nil)

// NewServer wires a Server from *Service and *MemberService.
// internalProjectID is the fixed platform-scope internal Project id
// (services/project.InternalProjectID's value, duplicated here the same way
// cmd/iam-admin's own internalServiceAccountProjectID constant is - this
// package cannot import services/project just for one constant) that audit
// events are scoped to (see audit.go).
func NewServer(organizations orgService, members memberService, internalProjectID string, opts ...ServerOption) *Server {
	s := &Server{
		organizations:     organizations,
		members:           members,
		internalProjectID: internalProjectID,
		audit:             auditlog.Discard,
		notifications:     platformevents.Discard,
		logger:            slog.Default(),
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// callerPrincipalID resolves the caller's identity from Traefik's
// ForwardAuth response headers (design doc 3章) - never from a request
// field, so a caller can't create an Organization or add/remove a member on
// behalf of a different principal.
func callerPrincipalID(ctx context.Context) (string, error) {
	return caller.PrincipalIDFromContext(ctx)
}

// requireUserCaller is callerPrincipalID for the RPCs that change an
// Organization, which only Users may call. A membership names only a principal
// ID, so a ServiceAccount can be stored as an owner, and whoever manages that
// account could then run the Organization.
func requireUserCaller(ctx context.Context) (string, error) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return "", err
	}
	if c.Principal.Type != rbac.PrincipalUser {
		return "", connect.NewError(connect.CodePermissionDenied, "organization: only a user may change an organization")
	}
	return c.Principal.ID, nil
}

// connectError maps this package's domain errors to Connect status codes.
// Any error not recognized here is logged and returned as a generic
// CodeInternal, so internal detail never reaches the client.
func (s *Server) connectError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, organizationrepo.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrNotMember), errors.Is(err, ErrNotOwner):
		return connect.NewError(connect.CodePermissionDenied, err.Error()).WithCause(err)
	case errors.Is(err, ErrOwnerNotUser):
		return connect.NewError(connect.CodeFailedPrecondition, ErrOwnerNotUser.Error()).WithCause(err)
	case errors.Is(err, ErrOwnerCheckUnavailable):
		return connect.NewError(connect.CodeUnavailable, ErrOwnerCheckUnavailable.Error()).WithCause(err)
	case errors.Is(err, ErrRequestIDTooLong):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, organizationrepo.ErrAlreadyMember):
		return connect.NewError(connect.CodeAlreadyExists, "the principal is already a member of the organization").WithCause(err)
	case errors.Is(err, organizationrepo.ErrLastOwner):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrAccessRemovalFailed):
		return connect.NewError(connect.CodeUnavailable, ErrAccessRemovalFailed.Error()).WithCause(ErrAccessRemovalFailed)
	default:
		return connecterr.Internal(ctx, s.logger, "organization", err)
	}
}

func organizationToProto(o organizationrepo.Organization) *organizationv1.Organization {
	return &organizationv1.Organization{
		OrganizationId: o.ID,
		Name:           o.Name,
		CreatedBy:      o.CreatedBy,
		CreateTime:     timestamppb.New(o.CreatedAt),
		UpdateTime:     timestamppb.New(o.UpdatedAt),
	}
}

func memberToProto(m organizationrepo.Member) *organizationv1.OrganizationMember {
	return &organizationv1.OrganizationMember{
		OrganizationId: m.OrganizationID,
		PrincipalId:    m.PrincipalID,
		Role:           m.Role,
		CreateTime:     timestamppb.New(m.CreatedAt),
	}
}

func (s *Server) CreateOrganization(ctx context.Context, req *organizationv1.CreateOrganizationRequest) (*organizationv1.Organization, error) {
	createdBy, err := requireUserCaller(ctx)
	if err != nil {
		return nil, err
	}
	o, err := s.organizations.CreateOrganization(ctx, req.GetName(), createdBy, req.GetRequestId())
	if err != nil {
		// Not recorded: with no Organization created there is nothing to
		// scope the event to.
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, auditActionOrganizationCreate, auditResourceOrganization, o.ID, organizationCreateMetadata(o.Name))
	s.recordOrganizationCreatedEvent(ctx, o.CreatedBy, o.Name)
	return organizationToProto(o), nil
}

func (s *Server) GetOrganization(ctx context.Context, req *organizationv1.GetOrganizationRequest) (*organizationv1.Organization, error) {
	callerID, err := callerPrincipalID(ctx)
	if err != nil {
		return nil, err
	}
	o, err := s.organizations.GetOrganization(ctx, req.GetOrganizationId(), callerID)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return organizationToProto(o), nil
}

func (s *Server) ListOrganizations(ctx context.Context, req *organizationv1.ListOrganizationsRequest) (*organizationv1.ListOrganizationsResponse, error) {
	callerID, err := callerPrincipalID(ctx)
	if err != nil {
		return nil, err
	}
	orgs, nextPageToken, err := s.organizations.ListOrganizations(ctx, callerID, int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	protoOrgs := make([]*organizationv1.Organization, len(orgs))
	for i, o := range orgs {
		protoOrgs[i] = organizationToProto(o)
	}
	return &organizationv1.ListOrganizationsResponse{Organizations: protoOrgs, NextPageToken: nextPageToken}, nil
}

func (s *Server) AddMember(ctx context.Context, req *organizationv1.AddMemberRequest) (*organizationv1.OrganizationMember, error) {
	callerID, err := requireUserCaller(ctx)
	if err != nil {
		return nil, err
	}
	m, err := s.members.AddMember(ctx, req.GetOrganizationId(), callerID, req.GetPrincipalId(), req.GetRole())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, auditActionMemberAdd, auditResourceMember, m.OrganizationID, memberEventMetadata(m.PrincipalID, m.Role))
	s.recordMemberAddedEvent(ctx, m.PrincipalID)
	return memberToProto(m), nil
}

func (s *Server) RemoveMember(ctx context.Context, req *organizationv1.RemoveMemberRequest) (*organizationv1.RemoveMemberResponse, error) {
	callerID, err := requireUserCaller(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.members.RemoveMember(ctx, req.GetOrganizationId(), callerID, req.GetPrincipalId()); err != nil {
		// The member is excluded even when removing their Project access failed,
		// so that is still recorded; the caller retries the removal (ADR-0139).
		if errors.Is(err, ErrAccessRemovalFailed) {
			s.recordEvent(ctx, auditActionMemberRemove, auditResourceMember, req.GetOrganizationId(), memberEventMetadata(req.GetPrincipalId(), ""))
			s.recordMemberRemovedEvent(ctx, req.GetPrincipalId())
		}
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, auditActionMemberRemove, auditResourceMember, req.GetOrganizationId(), memberEventMetadata(req.GetPrincipalId(), ""))
	s.recordMemberRemovedEvent(ctx, req.GetPrincipalId())
	return &organizationv1.RemoveMemberResponse{}, nil
}

func (s *Server) ListMembers(ctx context.Context, req *organizationv1.ListMembersRequest) (*organizationv1.ListMembersResponse, error) {
	callerID, err := callerPrincipalID(ctx)
	if err != nil {
		return nil, err
	}
	members, nextPageToken, err := s.members.ListMembers(ctx, req.GetOrganizationId(), callerID, int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	protoMembers := make([]*organizationv1.OrganizationMember, len(members))
	for i, m := range members {
		protoMembers[i] = memberToProto(m)
	}
	return &organizationv1.ListMembersResponse{Members: protoMembers, NextPageToken: nextPageToken}, nil
}
