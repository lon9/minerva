package project

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/connecterr"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/proto/paas/project/v1/projectv1connect"
)

// internalProjectCoreServiceEnabler is the subset of *Service PlatformServer
// needs: re-running every CoreServiceEnabler against InternalProjectID
// (ADR-0057).
type internalProjectCoreServiceEnabler interface {
	EnableCoreServicesForInternalProject(ctx context.Context) error
}

// projectStateReader is the subset of *Service GetProjectState needs.
type projectStateReader interface {
	GetProject(ctx context.Context, id string) (projectrepo.Project, error)
}

// deletionTaskOperator is the operator's way to move a FAILED deletion task
// (ADR-0077 Decision 1): *projectrepo.DeletionTaskRepository.
type deletionTaskOperator interface {
	RetryFailedTask(ctx context.Context, projectID, serviceName string) error
	SkipFailedTask(ctx context.Context, projectID, serviceName, skippedBy, reason string) error
}

// deletionTaskLister reads a Project's deletion tasks:
// *projectrepo.DeletionTaskRepository.
type deletionTaskLister interface {
	ListTasks(ctx context.Context, projectID string) ([]projectrepo.DeletionTask, error)
}

// deletionSummaryLister lists the Projects being deleted:
// *projectrepo.ProjectRepository.
type deletionSummaryLister interface {
	ListDeletions(ctx context.Context, states []projectrepo.ProjectState, pageSize int, pageToken string) ([]projectrepo.DeletionSummary, string, error)
}

// resourceExistenceChecker answers FindMissingResources: each method returns
// the subset of ids that do not exist (for Projects, also those already
// DELETED). *projectrepo.ProjectRepository and *projectrepo.EnvironmentRepository
// provide one method each; see NewResourceExistenceChecker.
type resourceExistenceChecker interface {
	FindMissingProjectIDs(ctx context.Context, ids []string) ([]string, error)
	FindMissingEnvironmentIDs(ctx context.Context, ids []string) ([]string, error)
}

// PlatformOption configures optional PlatformServer collaborators.
type PlatformOption func(*PlatformServer)

// WithDeletionTaskOperator enables RetryProjectDeletionTask and
// SkipProjectDeletionTask. Without it they return Unimplemented.
func WithDeletionTaskOperator(o deletionTaskOperator) PlatformOption {
	return func(s *PlatformServer) { s.tasks = o }
}

// WithDeletionStatusReader enables GetProjectDeletion. Without it the RPC
// returns Unimplemented.
func WithDeletionStatusReader(tasks deletionTaskLister, registry ServiceRegistry) PlatformOption {
	return func(s *PlatformServer) { s.taskLister, s.registry = tasks, registry }
}

// WithDeletionSummaryReader enables ListProjectDeletions. Without it the RPC
// returns Unimplemented.
func WithDeletionSummaryReader(l deletionSummaryLister) PlatformOption {
	return func(s *PlatformServer) { s.summaryLister = l }
}

// WithResourceExistenceChecker enables FindMissingResources. Without it the
// RPC returns Unimplemented.
func WithResourceExistenceChecker(c resourceExistenceChecker) PlatformOption {
	return func(s *PlatformServer) { s.existence = c }
}

// WithPlatformAuditRecorder makes the operator's retry and skip actions
// audited. A nil recorder is a no-op.
func WithPlatformAuditRecorder(r auditlog.Recorder) PlatformOption {
	return func(s *PlatformServer) {
		if r != nil {
			s.audit = r
		}
	}
}

// PlatformServer implements ProjectPlatformAdminService (ADR-0057): the
// bootstrap trigger and deletion-task operations (Operator or trusted system
// service, so platform automation can drive them) plus GetProjectState
// (ADR-0074 Decision 6, trusted-system-service only), following the same
// pattern as services/audit and services/notification's own PlatformServer -
// the caller's is_operator / trusted_system_service claim (ADR-0049, no IAM lookup), served on
// cmd/project-admin's existing internal-only listener alongside
// ServiceOperatorService, never behind the public Traefik entrypoint.
type PlatformServer struct {
	projectv1connect.UnimplementedProjectPlatformAdminServiceHandler
	enabler internalProjectCoreServiceEnabler
	states  projectStateReader
	// taskReader and taskNow back CheckTaskOpen (ADR-0157).
	taskReader taskGetter
	taskNow    func() time.Time
	tasks      deletionTaskOperator
	audit      auditlog.Recorder

	taskLister deletionTaskLister
	registry   ServiceRegistry

	summaryLister deletionSummaryLister

	existence resourceExistenceChecker

	clusters   clusterLister
	clusterOps clusterOperator
	// unusedClusterID is a cluster SetClusterState never activates.
	unusedClusterID string
	// configuredClusters reads project-admin's cluster list as it is now (the
	// list changes while the service runs); nil leaves it unchecked.
	configuredClusters func() []string
	alerts             alertSource
	quotas             quotaReserver
	organizations      projectOrganizationReader
	// organizationProjects backs ListProjectIdsByOrganization (ADR-0139).
	organizationProjects organizationProjectLister
	placements           environmentPlacementReader
}

var _ projectv1connect.ProjectPlatformAdminServiceHandler = (*PlatformServer)(nil)

// NewPlatformServer wires a PlatformServer. enabler and states must not be nil -
// mirrors services/audit.NewPlatformServer's fail-fast-at-construction
// pattern for a required dependency, so a wiring mistake in cmd/project-admin
// surfaces at startup rather than as a nil-pointer panic on the first call.
func NewPlatformServer(enabler internalProjectCoreServiceEnabler, states projectStateReader, opts ...PlatformOption) (*PlatformServer, error) {
	if enabler == nil {
		return nil, errors.New("project: PlatformServer requires a non-nil internalProjectCoreServiceEnabler")
	}
	if states == nil {
		return nil, errors.New("project: PlatformServer requires a non-nil projectStateReader")
	}
	s := &PlatformServer{enabler: enabler, states: states, audit: auditlog.Discard}
	for _, opt := range opts {
		opt(s)
	}
	return s, nil
}

type taskGetter interface {
	Get(ctx context.Context, id string) (projectrepo.Task, error)
}

// WithTaskReader makes CheckTaskOpen answer from tasks.
func WithTaskReader(tasks taskGetter, now func() time.Time) PlatformOption {
	return func(s *PlatformServer) { s.taskReader, s.taskNow = tasks, now }
}

// CheckTaskOpen reports whether task_id is an open Task of project_id, for the
// services that create resources a Task owns (ADR-0157). Every other case is
// the same refusal, so the caller learns nothing about other Projects' Tasks.
func (s *PlatformServer) CheckTaskOpen(ctx context.Context, req *projectv1.CheckTaskOpenRequest) (*projectv1.CheckTaskOpenResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if s.taskReader == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "project: tasks are not available")
	}
	t, err := s.taskReader.Get(ctx, req.GetTaskId())
	if err != nil && !errors.Is(err, projectrepo.ErrNotFound) {
		return nil, connecterr.Internal(ctx, nil, "project", err)
	}
	if err != nil || t.ProjectID != req.GetProjectId() || t.State != projectrepo.TaskActive || !t.ExpireTime.After(s.taskNow()) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, projectrepo.ErrTaskNotOpen.Error()).WithCause(projectrepo.ErrTaskNotOpen)
	}
	return &projectv1.CheckTaskOpenResponse{}, nil
}

// EnableCoreServicesForInternalProject re-runs CreateProject's
// CoreServiceEnabler step against the fixed internal Project (ADR-0057):
// the only way anything ever grants a mandatory core-service RoleBinding
// (e.g. notification-worker's "iam.security.reviewer") for that Project,
// since it never goes through CreateProject itself. Idempotent - safe for
// an Operator to re-run, e.g. after a new CoreServiceEnabler is wired up.
func (s *PlatformServer) EnableCoreServicesForInternalProject(ctx context.Context, req *projectv1.EnableCoreServicesForInternalProjectRequest) (*projectv1.EnableCoreServicesForInternalProjectResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireOperatorOrTrustedSystemService(); err != nil {
		return nil, err
	}
	if err := s.enabler.EnableCoreServicesForInternalProject(ctx); err != nil {
		return nil, connecterr.Internal(ctx, nil, "project", err)
	}
	return &projectv1.EnableCoreServicesForInternalProjectResponse{}, nil
}

// GetProjectState reports whether a Project has reached the final DELETED
// tombstone (ADR-0074 Decision 6), so a service can decide to stop working on
// a Project it missed the OnProjectDeleted call for, or is deletion reserved
// (ADR-0121), plus its cluster (ADR-0097). It returns nothing else about the
// Project, and an unknown project_id is all false rather than NotFound, so the
// RPC cannot be used to probe which Projects exist.
func (s *PlatformServer) GetProjectState(ctx context.Context, req *projectv1.GetProjectStateRequest) (*projectv1.GetProjectStateResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireOperatorOrTrustedSystemService(); err != nil {
		return nil, err
	}
	if req.GetProjectId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "project_id is required")
	}
	p, err := s.states.GetProject(ctx, req.GetProjectId())
	if errors.Is(err, projectrepo.ErrNotFound) {
		return &projectv1.GetProjectStateResponse{}, nil
	}
	if err != nil {
		return nil, connecterr.Internal(ctx, nil, "project", err)
	}
	return &projectv1.GetProjectStateResponse{
		Deleted:         p.State == projectrepo.StateDeleted,
		DeleteRequested: p.State == projectrepo.StateDeleteRequested,
		Deleting:        p.State == projectrepo.StateDeleting,
		ClusterId:       p.ClusterID,
	}, nil
}

const (
	auditActionDeletionTaskRetried = "project.projects.deletionTaskRetried"
	auditActionDeletionTaskSkipped = "project.projects.deletionTaskSkipped"
)

// RetryProjectDeletionTask puts a FAILED deletion task back to PENDING so the
// driver loop runs it again (ADR-0077 Decision 1).
func (s *PlatformServer) RetryProjectDeletionTask(ctx context.Context, req *projectv1.RetryProjectDeletionTaskRequest) (*projectv1.RetryProjectDeletionTaskResponse, error) {
	c, err := s.requireDeletionTaskOperator(caller.RequestHeaders(ctx), req.GetProjectId(), req.GetServiceName())
	if err != nil {
		return nil, err
	}
	projectID, serviceName := req.GetProjectId(), req.GetServiceName()
	err = s.tasks.RetryFailedTask(ctx, projectID, serviceName)
	s.recordDeletionTaskAction(ctx, c, auditActionDeletionTaskRetried, projectID, serviceName, "", err)
	if err != nil {
		return nil, deletionTaskError(err)
	}
	return &projectv1.RetryProjectDeletionTaskResponse{}, nil
}

// SkipProjectDeletionTask marks a FAILED deletion task SKIPPED so the cascade
// can move on without it (ADR-0074 addendum d). The reason is mandatory: it is
// the audit trail for abandoning a service's cleanup.
func (s *PlatformServer) SkipProjectDeletionTask(ctx context.Context, req *projectv1.SkipProjectDeletionTaskRequest) (*projectv1.SkipProjectDeletionTaskResponse, error) {
	c, err := s.requireDeletionTaskOperator(caller.RequestHeaders(ctx), req.GetProjectId(), req.GetServiceName())
	if err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(req.GetReason())
	if reason == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "reason is required")
	}
	if len(reason) > MaxDeletionFailureReasonBytes {
		return nil, connect.Errorf(connect.CodeInvalidArgument, "reason must be at most %d bytes", MaxDeletionFailureReasonBytes)
	}
	projectID, serviceName := req.GetProjectId(), req.GetServiceName()
	err = s.tasks.SkipFailedTask(ctx, projectID, serviceName, c.Principal.ID, reason)
	s.recordDeletionTaskAction(ctx, c, auditActionDeletionTaskSkipped, projectID, serviceName, reason, err)
	if err != nil {
		return nil, deletionTaskError(err)
	}
	return &projectv1.SkipProjectDeletionTaskResponse{}, nil
}

// requireDeletionTaskOperator is the shared preamble of the retry and skip
// RPCs: the operator guard first, then wiring and identifier checks.
func (s *PlatformServer) requireDeletionTaskOperator(h caller.Headers, projectID, serviceName string) (caller.Caller, error) {
	c, err := caller.FromHeaders(h)
	if err != nil {
		return caller.Caller{}, err
	}
	if err := c.RequireOperatorOrTrustedSystemService(); err != nil {
		return caller.Caller{}, err
	}
	if s.tasks == nil {
		return caller.Caller{}, connect.NewError(connect.CodeUnimplemented, "project deletion task operations are not enabled")
	}
	if projectID == "" || serviceName == "" {
		return caller.Caller{}, connect.NewError(connect.CodeInvalidArgument, "project_id and service_name are required")
	}
	if !auditlog.ValidProjectID(projectID) {
		return caller.Caller{}, connect.NewError(connect.CodeInvalidArgument, "project_id is not a valid project ID")
	}
	return c, nil
}

// recordDeletionTaskAction audits an operator's retry or skip, including the
// ones that failed: opErr decides the outcome.
func (s *PlatformServer) recordDeletionTaskAction(ctx context.Context, c caller.Caller, action, projectID, serviceName, reason string, opErr error) {
	// projectID was validated by requireDeletionTaskOperator.
	outcome := auditlog.OutcomeSuccess
	if opErr != nil {
		outcome = auditlog.OutcomeError
	}
	md := struct {
		ServiceName string `json:"service_name"`
		Reason      string `json:"reason,omitempty"`
	}{truncateUTF8(serviceName, maxAuditNameBytes), truncateUTF8(reason, maxAuditNameBytes)}
	b, err := json.Marshal(md)
	if err != nil {
		slog.Error("project: encode deletion task audit metadata", "project_id", projectID, "error", err)
		return
	}
	// The guard admits an Operator or a trusted system service (platform automation).
	actorType := auditlog.ActorServiceAccount
	if c.IsOperator {
		actorType = auditlog.ActorOperator
	}
	s.audit.Record(ctx, auditlog.Event{
		ProjectID:    strings.ToLower(projectID),
		ActorType:    actorType,
		ActorID:      c.Principal.ID,
		Action:       action,
		ResourceType: auditResourceProject,
		ResourceID:   strings.ToLower(projectID),
		Outcome:      outcome,
		Metadata:     auditlog.MetadataWithClientID(string(b), c.ClientID),
	})
}

// deletionTaskError maps a repository error to the RPC's Connect code.
func deletionTaskError(err error) error {
	switch {
	case errors.Is(err, projectrepo.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, "deletion task not found")
	case errors.Is(err, projectrepo.ErrTaskNotFailed):
		return connect.NewError(connect.CodeFailedPrecondition, "deletion task is not FAILED")
	default:
		slog.Error("project: operate on deletion task", "error", err)
		return connect.NewError(connect.CodeInternal, "internal error")
	}
}
