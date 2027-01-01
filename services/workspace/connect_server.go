package workspace

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect/v2"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/kubeerr"
	"github.com/lon9/minerva/pkg/permcheck"
	"github.com/lon9/minerva/pkg/taskowner"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
	"github.com/lon9/minerva/proto/paas/workspace/v1/workspacev1connect"
)

// workspaceOps is the subset of *Service the Connect handler needs.
type workspaceOps interface {
	CreateWorkspace(ctx context.Context, in CreateInput) (*paasv1beta1.Workspace, error)
	GetWorkspace(ctx context.Context, projectID, environmentID, id string) (*paasv1beta1.Workspace, error)
	ListWorkspaces(ctx context.Context, projectID, environmentID, name string, pageSize int, pageToken string) ([]paasv1beta1.Workspace, string, error)
	ListImages(ctx context.Context, projectID string) ([]string, string, error)
	DeleteWorkspace(ctx context.Context, projectID, environmentID, id string) error
	ExecCommand(ctx context.Context, in ExecInput) (ExecResult, error)
	StartExec(ctx context.Context, in StartExecInput) (string, error)
	GetExec(ctx context.Context, in GetExecInput) (ExecStatus, error)
	WriteFile(ctx context.Context, projectID, environmentID, id, path string, content []byte) (File, error)
	ReadFile(ctx context.Context, projectID, environmentID, id, path string) (File, error)
}

var _ workspaceOps = (*Service)(nil)

// Server implements workspacev1connect.WorkspaceServiceHandler.
type Server struct {
	ops    workspaceOps
	authz  permcheck.Checker
	audit  auditlog.Recorder
	logger *slog.Logger
}

var _ workspacev1connect.WorkspaceServiceHandler = (*Server)(nil)

// NewServer wires a Server. authz is typically a *pkg/authz.Client (ADR-0012).
func NewServer(ops workspaceOps, authz permcheck.Checker, opts ...ServerOption) *Server {
	s := &Server{ops: ops, authz: authz, audit: auditlog.Discard, logger: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// requirePermission denies unless the caller holds permissionKey on projectID. Every RPC calls it
// first; only afterwards is anything about the environment or workspace looked up.
func (s *Server) requirePermission(ctx context.Context, projectID, permissionKey string) error {
	return permcheck.Require(ctx, s.logger, s.authz, "workspace", projectID, permissionKey, permcheck.WithDeniedAudit(s.audit))
}

func (s *Server) CreateWorkspace(ctx context.Context, req *workspacev1.CreateWorkspaceRequest) (*workspacev1.Workspace, error) {
	projectID := req.GetProjectId()
	if err := s.requirePermission(ctx, projectID, PermissionCreate); err != nil {
		return nil, err
	}
	network, err := networkFromProto(req.GetNetwork())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if network == paasv1beta1.WorkspaceNetworkInternet {
		if err := s.requirePermission(ctx, projectID, PermissionUseInternet); err != nil {
			return nil, err
		}
	}
	if len(req.GetVolumes()) > 0 {
		if err := s.requirePermission(ctx, projectID, PermissionMountVolume); err != nil {
			return nil, err
		}
	}
	if len(req.GetApplicationAccess()) > 0 {
		if err := s.requirePermission(ctx, projectID, PermissionUseApplication); err != nil {
			return nil, err
		}
	}
	plan, err := planFromProto(req.GetPlan())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	ws, err := s.ops.CreateWorkspace(ctx, CreateInput{
		ApplicationAccess: accessFromProto(req.GetApplicationAccess()),
		Volumes:           volumesFromProto(req.GetVolumes()), TaskID: req.GetTaskId(),
		ProjectID: projectID, EnvironmentID: req.GetEnvironmentId(), Name: req.GetName(),
		DisplayName: req.GetDisplayName(), Image: req.GetImage(), Plan: plan, Network: network,
		TTL: time.Duration(req.GetTtlSeconds()) * time.Second,
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.record(ctx, projectID, auditActionCreate, ws.Name, auditlog.OutcomeSuccess, eventMetadata(
		"environment_id", req.GetEnvironmentId(), "image", ws.Spec.Image, "plan", string(ws.Spec.Plan),
		"network", string(ws.Spec.Network), "expire_time", ws.Spec.ExpireTime.UTC().Format(time.RFC3339),
		"volumes", volumeAuditList(ws.Spec.Volumes), "application_access", accessAuditList(ws.Spec.ApplicationAccess)))
	return toProto(ws), nil
}

func (s *Server) GetWorkspace(ctx context.Context, req *workspacev1.GetWorkspaceRequest) (*workspacev1.Workspace, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRead); err != nil {
		return nil, err
	}
	ws, err := s.ops.GetWorkspace(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetWorkspaceId())
	if err != nil {
		return nil, s.readError(ctx, err)
	}
	return toProto(ws), nil
}

func (s *Server) ListWorkspaces(ctx context.Context, req *workspacev1.ListWorkspacesRequest) (*workspacev1.ListWorkspacesResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRead); err != nil {
		return nil, err
	}
	items, next, err := s.ops.ListWorkspaces(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetName(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.readError(ctx, err)
	}
	out := make([]*workspacev1.Workspace, len(items))
	for i := range items {
		out[i] = toProto(&items[i])
	}
	return &workspacev1.ListWorkspacesResponse{Workspaces: out, NextPageToken: next}, nil
}

func (s *Server) ListWorkspaceImages(ctx context.Context, req *workspacev1.ListWorkspaceImagesRequest) (*workspacev1.ListWorkspaceImagesResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRead); err != nil {
		return nil, err
	}
	images, prefix, err := s.ops.ListImages(ctx, req.GetProjectId())
	if err != nil {
		return nil, s.readError(ctx, err)
	}
	return &workspacev1.ListWorkspaceImagesResponse{Images: images, ProjectImagePrefix: prefix}, nil
}

func (s *Server) DeleteWorkspace(ctx context.Context, req *workspacev1.DeleteWorkspaceRequest) (*workspacev1.DeleteWorkspaceResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionDelete); err != nil {
		return nil, err
	}
	if err := s.ops.DeleteWorkspace(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetWorkspaceId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.record(ctx, req.GetProjectId(), auditActionDelete, req.GetWorkspaceId(), auditlog.OutcomeSuccess,
		eventMetadata("environment_id", req.GetEnvironmentId()))
	return &workspacev1.DeleteWorkspaceResponse{}, nil
}

func (s *Server) ExecCommand(ctx context.Context, req *workspacev1.ExecCommandRequest) (*workspacev1.ExecCommandResponse, error) {
	projectID := req.GetProjectId()
	if err := s.requirePermission(ctx, projectID, PermissionExec); err != nil {
		return nil, err
	}
	res, err := s.ops.ExecCommand(ctx, ExecInput{
		ProjectID: projectID, EnvironmentID: req.GetEnvironmentId(), WorkspaceID: req.GetWorkspaceId(),
		Command: req.GetCommand(), Timeout: time.Duration(req.GetTimeoutSeconds()) * time.Second,
	})
	metadata := execMetadata(req.GetEnvironmentId(), req.GetCommand(), res)
	if err != nil {
		if sent(err) {
			s.record(ctx, projectID, auditActionExec, req.GetWorkspaceId(), auditlog.OutcomeError, metadata)
		}
		return nil, s.connectError(ctx, err)
	}
	s.record(ctx, projectID, auditActionExec, req.GetWorkspaceId(), auditlog.OutcomeSuccess, metadata)
	out := &workspacev1.ExecCommandResponse{
		Stdout: res.Stdout, Stderr: res.Stderr,
		StdoutTruncated: res.StdoutTruncated, StderrTruncated: res.StderrTruncated, TimedOut: res.TimedOut,
	}
	if res.ExitCode != nil {
		code := int32(*res.ExitCode)
		out.ExitCode = &code
	}
	return out, nil
}

func (s *Server) StartExec(ctx context.Context, req *workspacev1.StartExecRequest) (*workspacev1.StartExecResponse, error) {
	projectID := req.GetProjectId()
	if err := s.requirePermission(ctx, projectID, PermissionExec); err != nil {
		return nil, err
	}
	id, err := s.ops.StartExec(ctx, StartExecInput{
		ProjectID: projectID, EnvironmentID: req.GetEnvironmentId(), WorkspaceID: req.GetWorkspaceId(),
		Command: req.GetCommand(), Timeout: time.Duration(req.GetTimeoutSeconds()) * time.Second,
	})
	metadata := execMetadata(req.GetEnvironmentId(), req.GetCommand(), ExecResult{}, "exec_id", id)
	if err != nil {
		if sent(err) {
			s.record(ctx, projectID, auditActionExec, req.GetWorkspaceId(), auditlog.OutcomeError, metadata)
		}
		return nil, s.connectError(ctx, err)
	}
	s.record(ctx, projectID, auditActionExec, req.GetWorkspaceId(), auditlog.OutcomeSuccess, metadata)
	return &workspacev1.StartExecResponse{ExecId: id}, nil
}

func (s *Server) GetExec(ctx context.Context, req *workspacev1.GetExecRequest) (*workspacev1.GetExecResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionExec); err != nil {
		return nil, err
	}
	st, err := s.ops.GetExec(ctx, GetExecInput{
		ProjectID: req.GetProjectId(), EnvironmentID: req.GetEnvironmentId(), WorkspaceID: req.GetWorkspaceId(),
		ExecID: req.GetExecId(), StdoutOffset: req.GetStdoutOffset(), StderrOffset: req.GetStderrOffset(),
		Wait: time.Duration(req.GetWaitSeconds()) * time.Second,
	})
	if err != nil {
		return nil, s.readError(ctx, err)
	}
	out := &workspacev1.GetExecResponse{
		Status: execStatus(st.State),
		Stdout: st.Stdout, Stderr: st.Stderr,
		StdoutNextOffset: st.StdoutNext, StderrNextOffset: st.StderrNext, MoreOutput: st.MoreOutput,
	}
	if st.ExitCode != nil {
		code := int32(*st.ExitCode)
		out.ExitCode = &code
	}
	return out, nil
}

// execStatus is the common status of a command (ADR-0136). A command that ended
// by itself is AVAILABLE whatever it exited with: the platform did what it was
// asked, and exit_code is the command's own result.
func execStatus(s ExecState) *commonv1.ResourceStatus {
	switch s {
	case ExecRunning:
		return &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Running"}
	case ExecExited:
		return &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Exited"}
	case ExecTimedOut:
		return &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, Reason: "TimedOut", Message: "the command was killed at its time limit"}
	}
	return &commonv1.ResourceStatus{}
}

func (s *Server) WriteFile(ctx context.Context, req *workspacev1.WriteFileRequest) (*workspacev1.WriteFileResponse, error) {
	projectID := req.GetProjectId()
	if err := s.requirePermission(ctx, projectID, PermissionExec); err != nil {
		return nil, err
	}
	var content []byte
	switch c := req.GetContent().(type) {
	case *workspacev1.WriteFileRequest_Text:
		content = []byte(c.Text)
	case *workspacev1.WriteFileRequest_Data:
		content = c.Data
	default:
		return nil, s.connectError(ctx, invalidArgument("give the content as text or data"))
	}
	file, err := s.ops.WriteFile(ctx, projectID, req.GetEnvironmentId(), req.GetWorkspaceId(), req.GetPath(), content)
	metadata := eventMetadata("environment_id", req.GetEnvironmentId(), "path", req.GetPath(), "size_bytes", strconv.Itoa(len(content)))
	if err != nil {
		if sent(err) {
			s.record(ctx, projectID, auditActionFileWrite, req.GetWorkspaceId(), auditlog.OutcomeError, metadata)
		}
		return nil, s.connectError(ctx, err)
	}
	s.record(ctx, projectID, auditActionFileWrite, req.GetWorkspaceId(), auditlog.OutcomeSuccess, metadata)
	return &workspacev1.WriteFileResponse{Path: file.Path, SizeBytes: int32(len(file.Content)), Sha256: file.SHA256}, nil
}

func (s *Server) ReadFile(ctx context.Context, req *workspacev1.ReadFileRequest) (*workspacev1.ReadFileResponse, error) {
	projectID := req.GetProjectId()
	if err := s.requirePermission(ctx, projectID, PermissionExec); err != nil {
		return nil, err
	}
	file, err := s.ops.ReadFile(ctx, projectID, req.GetEnvironmentId(), req.GetWorkspaceId(), req.GetPath())
	if err != nil {
		if sent(err) {
			s.record(ctx, projectID, auditActionFileRead, req.GetWorkspaceId(), auditlog.OutcomeError,
				eventMetadata("environment_id", req.GetEnvironmentId(), "path", req.GetPath()))
		}
		return nil, s.connectError(ctx, err)
	}
	s.record(ctx, projectID, auditActionFileRead, req.GetWorkspaceId(), auditlog.OutcomeSuccess,
		eventMetadata("environment_id", req.GetEnvironmentId(), "path", file.Path, "size_bytes", strconv.Itoa(len(file.Content))))
	out := &workspacev1.ReadFileResponse{SizeBytes: int32(len(file.Content)), Sha256: file.SHA256}
	if utf8.Valid(file.Content) {
		out.Content = &workspacev1.ReadFileResponse_Text{Text: string(file.Content)}
	} else {
		out.Content = &workspacev1.ReadFileResponse_Data{Data: file.Content}
	}
	return out, nil
}

// readError is connectError for a read: an API server that is struggling is UNAVAILABLE, so the
// caller repeats the read instead of taking it for a fault.
func (s *Server) readError(ctx context.Context, err error) error {
	if ctx.Err() == nil && kubeerr.Transient(err) {
		return connecterr.Unavailable(ctx, s.logger, "workspace", err)
	}
	return s.connectError(ctx, err)
}

func (s *Server) connectError(ctx context.Context, err error) error {
	if refused := taskowner.ConnectError(err); refused != nil {
		return refused
	}
	var notReady *envensure.NamespaceNotReadyError
	switch {
	case errors.As(err, &notReady):
		return connect.NewError(connect.CodeUnavailable, err.Error()).WithCause(err)
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrFileNotFound), errors.Is(err, ErrExecNotFound), errors.Is(err, envensure.ErrEnvironmentNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvalidArgument):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, ErrDuplicateName):
		return connect.NewError(connect.CodeAlreadyExists, err.Error()).WithCause(err)
	case errors.Is(err, ErrLimitExceeded):
		return connecterr.WithReason(connect.NewError(connect.CodeResourceExhausted, err.Error()).WithCause(err), connecterr.ReasonQuotaExceeded)
	case errors.Is(err, ErrFileTooLarge):
		return connect.NewError(connect.CodeResourceExhausted, err.Error()).WithCause(err)
	case errors.Is(err, ErrNotReady):
		return connecterr.WithReason(connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err), connecterr.ReasonStateConflict)
	case errors.Is(err, ErrFileOperation), errors.Is(err, ErrVolumeUnusable), errors.Is(err, ErrApplicationUnusable):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrTransfer):
		return connect.NewError(connect.CodeAborted, err.Error()).WithCause(err)
	default:
		return connecterr.Internal(ctx, s.logger, "workspace", err)
	}
}
