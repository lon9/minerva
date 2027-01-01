package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/pagetoken"
	"github.com/lon9/minerva/pkg/permcheck"
	registryv1 "github.com/lon9/minerva/proto/paas/registry/v1"
	"github.com/lon9/minerva/proto/paas/registry/v1/registryv1connect"
)

// Audit action names (audit-log-design.md 4.1節): service.resource.verb.
const (
	auditActionRepositoryDelete = "registry.repositories.delete"
	auditActionTagDelete        = "registry.tags.delete"
)

// zotOps is the subset of *ZotClient the handler needs.
type zotOps interface {
	ListRepositories(ctx context.Context, projectID string) ([]string, error)
	ListTags(ctx context.Context, projectID, repository string) ([]string, error)
	DeleteRepository(ctx context.Context, projectID, repository string) (int, error)
	DeleteTag(ctx context.Context, projectID, repository, tag string) error
}

// repositoryZot is what RepositoryServer needs: zotOps plus resolving a tag to
// its manifest digest (ErrRepositoryNotFound when there is none).
type repositoryZot interface {
	zotOps
	TagDigest(ctx context.Context, projectID, repository, tag string) (string, error)
}

// RepositoryServer implements RegistryService. Every RPC authorizes against the
// request's project_id first (read for listing, delete for deletion), so an
// unauthorized caller learns nothing about which repositories exist.
type RepositoryServer struct {
	zot    repositoryZot
	authz  permcheck.Checker
	audit  auditlog.Recorder
	logger *slog.Logger
	// usage, when set, is asked before a delete whether a running workload uses the image.
	usage ImageUsageChecker
}

var _ registryv1connect.RegistryServiceHandler = (*RepositoryServer)(nil)

// RepositoryServerOption configures optional RepositoryServer collaborators.
type RepositoryServerOption func(*RepositoryServer)

// WithRepositoryAuditRecorder makes the server record successful deletions.
// Recording never changes an RPC's result.
func WithRepositoryAuditRecorder(r auditlog.Recorder) RepositoryServerOption {
	return func(s *RepositoryServer) {
		if r != nil {
			s.audit = r
		}
	}
}

// WithImageUsage makes DeleteTag and DeleteRepository refuse to remove an image
// a running workload uses (FailedPrecondition), and fail closed (Unavailable)
// when that cannot be determined. Without it deletes are not checked.
func WithImageUsage(c ImageUsageChecker) RepositoryServerOption {
	return func(s *RepositoryServer) { s.usage = c }
}

// WithRepositoryLogger sets the logger that receives backend error detail.
func WithRepositoryLogger(l *slog.Logger) RepositoryServerOption {
	return func(s *RepositoryServer) {
		if l != nil {
			s.logger = l
		}
	}
}

// NewRepositoryServer wires a RepositoryServer. authz is typically a
// *pkg/authz.Client (Node Agent UDS first, direct IAM Authz as fallback, ADR-0012).
func NewRepositoryServer(zot repositoryZot, authz permcheck.Checker, opts ...RepositoryServerOption) *RepositoryServer {
	s := &RepositoryServer{zot: zot, authz: authz, audit: auditlog.Discard, logger: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *RepositoryServer) require(ctx context.Context, projectID, permissionKey string) error {
	return permcheck.Require(ctx, s.logger, s.authz, "registry", projectID, permissionKey)
}

// requireDelete checks the delete permission and, when the caller is refused,
// audits the refusal (IMP-26): an attempt to delete images that was turned away
// is as relevant to a Project's trail as one that went through. An outage of the
// permission check is recorded as an error, not as the caller being refused.
// The project_id and repository come from the request and a refused caller
// controls them, so the event is written only for a project_id shaped like a
// real Project, with the repository name bounded and no tag.
func (s *RepositoryServer) requireDelete(ctx context.Context, projectID, action, repository string) error {
	err := s.require(ctx, projectID, PermissionRepositoriesDelete)
	if err == nil {
		return nil
	}
	outcome := auditlog.OutcomeDenied
	switch {
	case errors.Is(err, permcheck.ErrCheckFailed):
		outcome = auditlog.OutcomeError
	case connect.CodeOf(err) != connect.CodePermissionDenied:
		return err
	}
	if auditlog.ValidProjectID(projectID) {
		s.recordDelete(ctx, strings.ToLower(projectID), action, idfmt.TruncateUTF8(repository, maxAuditRepositoryBytes), outcome, deletedMetadata{})
	}
	return err
}

// maxAuditRepositoryBytes bounds a repository name copied from a refused request.
const maxAuditRepositoryBytes = 256

func (s *RepositoryServer) ListRepositories(ctx context.Context, req *registryv1.ListRepositoriesRequest) (*registryv1.ListRepositoriesResponse, error) {
	if err := s.require(ctx, req.GetProjectId(), PermissionRepositoriesRead); err != nil {
		return nil, err
	}
	after, err := pagetoken.DecodeName(req.GetPageToken())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errMalformedPageToken.Error()).WithCause(errMalformedPageToken)
	}
	repos, err := s.zot.ListRepositories(ctx, req.GetProjectId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	page, next := pageByName(repos, req.GetPageSize(), after)
	return &registryv1.ListRepositoriesResponse{Repositories: page, NextPageToken: next}, nil
}

func (s *RepositoryServer) ListTags(ctx context.Context, req *registryv1.ListTagsRequest) (*registryv1.ListTagsResponse, error) {
	if err := s.require(ctx, req.GetProjectId(), PermissionRepositoriesRead); err != nil {
		return nil, err
	}
	after, err := pagetoken.DecodeName(req.GetPageToken())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errMalformedPageToken.Error()).WithCause(errMalformedPageToken)
	}
	tags, err := s.zot.ListTags(ctx, req.GetProjectId(), req.GetRepositoryName())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	page, next := pageByName(tags, req.GetPageSize(), after)
	return &registryv1.ListTagsResponse{Tags: page, NextPageToken: next}, nil
}

func (s *RepositoryServer) DeleteRepository(ctx context.Context, req *registryv1.DeleteRepositoryRequest) (*registryv1.DeleteRepositoryResponse, error) {
	if err := s.requireDelete(ctx, req.GetProjectId(), auditActionRepositoryDelete, req.GetRepositoryName()); err != nil {
		return nil, err
	}
	if err := s.refuseIfInUse(ctx, req.GetProjectId(), auditActionRepositoryDelete, req.GetRepositoryName(), "", ""); err != nil {
		return nil, err
	}
	deleted, err := s.zot.DeleteRepository(ctx, req.GetProjectId(), req.GetRepositoryName())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordDelete(ctx, req.GetProjectId(), auditActionRepositoryDelete, req.GetRepositoryName(), auditlog.OutcomeSuccess, deletedMetadata{DeletedTagCount: &deleted})
	return &registryv1.DeleteRepositoryResponse{DeletedTagCount: int32(deleted)}, nil //nolint:gosec // bounded by zot's tag list
}

func (s *RepositoryServer) DeleteTag(ctx context.Context, req *registryv1.DeleteTagRequest) (*registryv1.DeleteTagResponse, error) {
	if err := s.requireDelete(ctx, req.GetProjectId(), auditActionTagDelete, req.GetRepositoryName()); err != nil {
		return nil, err
	}
	if err := s.refuseTagIfInUse(ctx, req.GetProjectId(), req.GetRepositoryName(), req.GetTagName()); err != nil {
		return nil, err
	}
	if err := s.zot.DeleteTag(ctx, req.GetProjectId(), req.GetRepositoryName(), req.GetTagName()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordDelete(ctx, req.GetProjectId(), auditActionTagDelete, req.GetRepositoryName(), auditlog.OutcomeSuccess, deletedMetadata{Tag: req.GetTagName()})
	return &registryv1.DeleteTagResponse{}, nil
}

// refuseTagIfInUse resolves the tag to its digest and asks whether a running
// Release uses that image. A tag zot does not know is left for the delete to
// answer NotFound.
func (s *RepositoryServer) refuseTagIfInUse(ctx context.Context, projectID, repository, tag string) error {
	if s.usage == nil {
		return nil
	}
	digest, err := s.zot.TagDigest(ctx, projectID, repository, tag)
	if errors.Is(err, ErrRepositoryNotFound) {
		return nil
	}
	if err != nil {
		return s.connectError(ctx, err)
	}
	return s.refuseIfInUse(ctx, projectID, auditActionTagDelete, repository, digest, tag)
}

// refuseIfInUse returns FailedPrecondition when a running workload uses the image
// (digest empty: any image of the repository), and Unavailable when that cannot
// be determined: deleting on an unknown answer could break a running Application.
func (s *RepositoryServer) refuseIfInUse(ctx context.Context, projectID, action, repository, digest, tag string) error {
	if s.usage == nil {
		return nil
	}
	usage, err := s.usage.WorkloadsUsingImage(ctx, projectID, repository, digest)
	if err != nil {
		s.logger.ErrorContext(ctx, "registry: could not tell whether the image is in use", "project_id", projectID, "repository", repository, "error", err)
		return connect.NewError(connect.CodeUnavailable, errImageUsageUnknown.Error()).WithCause(errImageUsageUnknown)
	}
	if usage.Total == 0 {
		return nil
	}
	s.recordDelete(ctx, projectID, action, repository, auditlog.OutcomeDenied, deletedMetadata{Tag: tag, Reason: "image_in_use"})
	msg := fmt.Sprintf("the image is used by %d running workload(s)", usage.Total)
	if len(usage.Users) > 0 {
		u := usage.Users[0]
		msg += fmt.Sprintf(", for example %s %s in environment %s", u.Kind, u.WorkloadID, u.EnvironmentID)
	}
	return connect.NewError(connect.CodeFailedPrecondition, msg+"; deploy a different image first")
}

var errImageUsageUnknown = errors.New("could not check whether the image is in use; try again")

// Page sizes of ListRepositories / ListTags (IMP-29).
const (
	defaultListPageSize = 100
	maxListPageSize     = 500
)

var errMalformedPageToken = errors.New("page_token is malformed")

// pageByName returns the names that sort after `after`, at most pageSize of
// them (clamped), and the token for the next page ("" on the last page). zot's
// own listing is read in full by the client; this bounds the response.
func pageByName(names []string, pageSize int32, after string) ([]string, string) {
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	start := sort.SearchStrings(sorted, after)
	if start < len(sorted) && sorted[start] == after {
		start++
	}
	rest := sorted[start:]
	size := apipage.Clamp(int(pageSize), defaultListPageSize, maxListPageSize)
	if len(rest) <= size {
		return rest, ""
	}
	return rest[:size], pagetoken.EncodeName(rest[size-1])
}

type deletedMetadata struct {
	Tag             string `json:"tag,omitempty"`
	Reason          string `json:"reason,omitempty"`
	DeletedTagCount *int   `json:"deleted_tag_count,omitempty"`
}

// recordDelete records one deletion attempt, attributed to the caller in
// req's ForwardAuth headers. A request with no identifiable caller is not
// recorded: an event needs an actor (and require already refused it).
func (s *RepositoryServer) recordDelete(ctx context.Context, projectID, action, repository string, outcome auditlog.Outcome, meta deletedMetadata) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return
	}
	actor := auditcaller.ActorType(c)
	// The tag is caller-chosen but already validated as a short OCI tag by zot's
	// client before the delete succeeded, so it cannot blow the metadata limit.
	encoded, _ := json.Marshal(meta)
	s.audit.Record(ctx, auditlog.Event{
		ProjectID:    projectID,
		ActorType:    actor,
		ActorID:      c.Principal.ID,
		Action:       action,
		ResourceType: auditResourceRepository,
		ResourceID:   repository,
		Outcome:      outcome,
		Metadata:     auditlog.MetadataWithClientID(string(encoded), c.ClientID),
	})
}

// connectError maps zot errors to Connect codes. Backend detail is logged and
// never returned, so a tenant cannot learn zot's address or failure text.
func (s *RepositoryServer) connectError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, ErrInvalidName):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, ErrRepositoryNotFound):
		return connect.NewError(connect.CodeNotFound, ErrRepositoryNotFound.Error()).WithCause(ErrRepositoryNotFound)
	case errors.Is(err, ErrZotUnavailable):
		return connecterr.Unavailable(ctx, s.logger, "registry", err)
	default:
		return connecterr.Internal(ctx, s.logger, "registry", err)
	}
}
