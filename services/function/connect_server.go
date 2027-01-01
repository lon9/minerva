package function

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"

	"github.com/lon9/minerva/pkg/caller"

	"connectrpc.com/connect/v2"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/permcheck"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/proto/paas/function/v1/functionv1connect"
	"github.com/lon9/minerva/services/build"
)

// functionOps is the subset of *Service the Connect handler needs.
type functionOps interface {
	CreateFunction(ctx context.Context, in CreateInput) (*paasv1beta1.Function, error)
	GetFunction(ctx context.Context, projectID, environmentID, functionID string) (*paasv1beta1.Function, error)
	ListFunctions(ctx context.Context, projectID, environmentID, name string, pageSize int, pageToken string) ([]paasv1beta1.Function, string, error)
	UpdateFunction(ctx context.Context, in UpdateInput) (*paasv1beta1.Function, error)
	DeleteFunction(ctx context.Context, projectID, environmentID, functionID string) error
	CreateFunctionVersion(ctx context.Context, in CreateVersionInput) (*paasv1beta1.FunctionVersion, error)
	GetFunctionVersion(ctx context.Context, projectID, environmentID, versionID string) (*paasv1beta1.FunctionVersion, error)
	ListFunctionVersions(ctx context.Context, projectID, environmentID, functionID string, pageSize int, pageToken string) ([]paasv1beta1.FunctionVersion, string, error)
	ActivateFunctionVersion(ctx context.Context, projectID, environmentID, functionID, versionID string) (*paasv1beta1.Function, error)
	DeployFunction(ctx context.Context, in DeployInput) (DeployResult, error)
	GetFunctionSource(ctx context.Context, projectID, environmentID, functionID, versionID string) (SourceResult, error)
}

var _ functionOps = (*Service)(nil)

// Server implements functionv1connect.FunctionServiceHandler.
type Server struct {
	ops    functionOps
	invoke Invoker
	authz  permcheck.Checker
	audit  auditlog.Recorder
	logger *slog.Logger
}

var _ functionv1connect.FunctionServiceHandler = (*Server)(nil)

// NewServer wires a Server. authz is typically a *pkg/authz.Client (Node Agent
// UDS first, direct IAM Authz as fallback, ADR-0012).
func NewServer(ops functionOps, authz permcheck.Checker, opts ...ServerOption) *Server {
	s := &Server{ops: ops, authz: authz, audit: auditlog.Discard, logger: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// requirePermission denies unless the caller holds permissionKey on projectID.
// Authorisation is always on the request's project_id, and only afterwards does
// the service confirm the environment belongs to that project, so an
// unauthorised caller learns nothing about which ids exist.
func (s *Server) requirePermission(ctx context.Context, projectID, permissionKey string) error {
	return permcheck.Require(ctx, s.logger, s.authz, "function", projectID, permissionKey, permcheck.WithDeniedAudit(s.audit))
}

func (s *Server) CreateFunction(ctx context.Context, req *functionv1.CreateFunctionRequest) (*functionv1.Function, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionFunctionsCreate); err != nil {
		return nil, err
	}
	settings, err := settingsFromProto(req.GetSettings())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	fn, err := s.ops.CreateFunction(ctx, CreateInput{
		ProjectID: req.GetProjectId(), EnvironmentID: req.GetEnvironmentId(), Name: req.GetName(), Settings: settings, Labels: req.GetLabels(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionFunctionCreate, auditResourceFunction, fn.Name, functionEventMetadata(req.GetEnvironmentId(), fn))
	return functionToProto(fn), nil
}

func (s *Server) GetFunction(ctx context.Context, req *functionv1.GetFunctionRequest) (*functionv1.Function, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionFunctionsRead); err != nil {
		return nil, err
	}
	fn, err := s.ops.GetFunction(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetFunctionId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return functionToProto(fn), nil
}

func (s *Server) ListFunctions(ctx context.Context, req *functionv1.ListFunctionsRequest) (*functionv1.ListFunctionsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionFunctionsRead); err != nil {
		return nil, err
	}
	fns, next, err := s.ops.ListFunctions(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetName(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*functionv1.Function, len(fns))
	for i := range fns {
		out[i] = functionToProto(&fns[i])
	}
	return &functionv1.ListFunctionsResponse{Functions: out, NextPageToken: next}, nil
}

func (s *Server) UpdateFunction(ctx context.Context, req *functionv1.UpdateFunctionRequest) (*functionv1.Function, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionFunctionsUpdate); err != nil {
		return nil, err
	}
	fn, err := s.ops.UpdateFunction(ctx, UpdateInput{
		ProjectID: req.GetProjectId(), EnvironmentID: req.GetEnvironmentId(), FunctionID: req.GetFunctionId(),
		Resource: req.GetResource(), UpdateMask: req.GetUpdateMask(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionFunctionUpdate, auditResourceFunction, fn.Name, functionEventMetadata(req.GetEnvironmentId(), fn))
	return functionToProto(fn), nil
}

func (s *Server) DeleteFunction(ctx context.Context, req *functionv1.DeleteFunctionRequest) (*functionv1.DeleteFunctionResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionFunctionsDelete); err != nil {
		return nil, err
	}
	if err := s.ops.DeleteFunction(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetFunctionId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionFunctionDelete, auditResourceFunction, req.GetFunctionId(), eventMetadata("environment_id", req.GetEnvironmentId()))
	return &functionv1.DeleteFunctionResponse{}, nil
}

func (s *Server) CreateFunctionVersion(ctx context.Context, req *functionv1.CreateFunctionVersionRequest) (*functionv1.FunctionVersion, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionVersionsCreate); err != nil {
		return nil, err
	}
	v, err := s.ops.CreateFunctionVersion(ctx, CreateVersionInput{
		ProjectID: req.GetProjectId(), EnvironmentID: req.GetEnvironmentId(), FunctionID: req.GetFunctionId(),
		BuildID: req.GetBuildId(), EntryPoint: req.GetEntryPoint(), RequestID: req.GetRequestId(),
		Container: containerFromProto(req.GetContainer()), ConfigRef: req.GetConfigRef(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionVersionCreate, auditResourceFunctionVersion, v.Name,
		eventMetadata("environment_id", req.GetEnvironmentId(), "function_id", v.Spec.FunctionRef, "build_id", v.Spec.BuildRef))
	return versionToProto(v), nil
}

func (s *Server) GetFunctionVersion(ctx context.Context, req *functionv1.GetFunctionVersionRequest) (*functionv1.FunctionVersion, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionVersionsRead); err != nil {
		return nil, err
	}
	v, err := s.ops.GetFunctionVersion(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetFunctionVersionId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return versionToProto(v), nil
}

func (s *Server) ListFunctionVersions(ctx context.Context, req *functionv1.ListFunctionVersionsRequest) (*functionv1.ListFunctionVersionsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionVersionsRead); err != nil {
		return nil, err
	}
	versions, next, err := s.ops.ListFunctionVersions(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetFunctionId(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*functionv1.FunctionVersion, len(versions))
	for i := range versions {
		out[i] = versionToProto(&versions[i])
	}
	return &functionv1.ListFunctionVersionsResponse{Versions: out, NextPageToken: next}, nil
}

func (s *Server) ActivateFunctionVersion(ctx context.Context, req *functionv1.ActivateFunctionVersionRequest) (*functionv1.Function, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionVersionsUpdate); err != nil {
		return nil, err
	}
	fn, err := s.ops.ActivateFunctionVersion(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetFunctionId(), req.GetFunctionVersionId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionVersionActivate, auditResourceFunction, fn.Name,
		eventMetadata("environment_id", req.GetEnvironmentId(), "function_version_id", req.GetFunctionVersionId()))
	return functionToProto(fn), nil
}

func (s *Server) DeployFunction(ctx context.Context, req *functionv1.DeployFunctionRequest) (*functionv1.DeployFunctionResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionVersionsCreate); err != nil {
		return nil, err
	}
	// The new version starts serving, as with ActivateFunctionVersion.
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionVersionsUpdate); err != nil {
		return nil, err
	}
	res, err := s.ops.DeployFunction(ctx, DeployInput{
		ProjectID: req.GetProjectId(), EnvironmentID: req.GetEnvironmentId(), FunctionID: req.GetFunctionId(),
		Source: req.GetSource(), EntryPoint: req.GetEntryPoint(), Runtime: req.GetRuntime(),
		Container: containerFromProto(req.GetContainer()), ConfigRef: req.GetConfigRef(),
		RequestID: req.GetRequestId(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionFunctionDeploy, auditResourceFunction, req.GetFunctionId(),
		eventMetadata(append([]string{"environment_id", req.GetEnvironmentId(), "build_id", res.BuildID, "function_version_id", res.VersionID},
			sourceAuditFields(req.GetSource())...)...))
	return &functionv1.DeployFunctionResponse{BuildId: res.BuildID, FunctionVersionId: res.VersionID}, nil
}

// GetFunctionSource returns the inline source files of a version (ADR-0114).
func (s *Server) GetFunctionSource(ctx context.Context, req *functionv1.GetFunctionSourceRequest) (*functionv1.GetFunctionSourceResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionSourceRead); err != nil {
		return nil, err
	}
	res, err := s.ops.GetFunctionSource(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetFunctionId(), req.GetFunctionVersionId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &functionv1.GetFunctionSourceResponse{
		FunctionVersionId: res.VersionID,
		Files:             build.InlineFilesToProto(&paasv1beta1.InlineSource{Files: res.Files}),
		Runtime:           res.Runtime,
		EntryPoint:        res.EntryPoint,
	}, nil
}

// InvokeFunction sends one request to the Function's public endpoint with the
// caller's own bearer token (ADR-0113). The Function's HTTP status is data in
// the response; only a request that could not be delivered is an RPC error.
func (s *Server) InvokeFunction(ctx context.Context, req *functionv1.InvokeFunctionRequest) (*functionv1.InvokeFunctionResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionInvoke); err != nil {
		return nil, err
	}
	if s.invoke == nil {
		return nil, s.connectError(ctx, ErrInvokeUnavailable)
	}
	headers, err := validateInvokeRequest(req.GetMethod(), req.GetPath(), req.GetHeaders(), req.GetBody())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	fn, err := s.ops.GetFunction(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetFunctionId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if fn.Status.Hostname == "" {
		return nil, s.connectError(ctx, ErrNotInvocable)
	}
	authorization, err := bearerFor(fn, caller.RequestHeaders(ctx).Get("Authorization"))
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	res, err := s.invoke.Invoke(ctx, InvokeInput{
		Method: req.GetMethod(), Path: req.GetPath(), Headers: headers, Body: req.GetBody(),
		Hostname: fn.Status.Hostname, Authorization: authorization, Timeout: invokeTimeout(fn),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionFunctionInvoke, auditResourceFunction, req.GetFunctionId(),
		eventMetadata("environment_id", req.GetEnvironmentId(), "method", req.GetMethod(),
			"path", pathWithoutQuery(req.GetPath()), "status_code", strconv.Itoa(res.StatusCode),
			"duration_ms", strconv.FormatInt(res.Duration.Milliseconds(), 10)))
	return &functionv1.InvokeFunctionResponse{
		StatusCode: int32(res.StatusCode), Headers: res.Headers, Body: res.Body,
		Truncated: res.Truncated, DurationMs: res.Duration.Milliseconds(),
	}, nil
}

func pathWithoutQuery(path string) string {
	p, _, _ := strings.Cut(path, "?")
	return p
}

// connectError maps service errors to Connect codes. The text of an unexpected
// error is logged server-side and never returned to the caller.
func (s *Server) connectError(ctx context.Context, err error) error {
	var notReady *envensure.NamespaceNotReadyError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &notReady):
		return connect.NewError(connect.CodeUnavailable, err.Error()).WithCause(err)
	case errors.Is(err, ErrFunctionNotFound), errors.Is(err, ErrVersionNotFound), errors.Is(err, ErrBuildNotFound),
		errors.Is(err, envensure.ErrEnvironmentNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvalidArgument), errors.Is(err, etag.ErrRequired):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, ErrNameTaken):
		return connect.NewError(connect.CodeAlreadyExists, err.Error()).WithCause(err)
	case errors.Is(err, ErrQuotaExceeded):
		return connecterr.WithReason(connect.NewError(connect.CodeResourceExhausted, err.Error()).WithCause(err), connecterr.ReasonQuotaExceeded)
	case errors.Is(err, ErrProjectNotActive), errors.Is(err, ErrBuildNotSucceeded):
		return connecterr.WithReason(connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err), connecterr.ReasonStateConflict)
	case errors.Is(err, ErrNoInlineSource), errors.Is(err, ErrInvokeUnavailable), errors.Is(err, ErrNotInvocable):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvokeUnauthenticated):
		return connect.NewError(connect.CodeUnauthenticated, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvokeTimeout):
		return connect.NewError(connect.CodeDeadlineExceeded, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvokeFailed):
		s.logger.WarnContext(ctx, "function: invoke failed", "error", err)
		return connect.NewError(connect.CodeUnavailable, ErrInvokeFailed.Error()).WithCause(ErrInvokeFailed)
	case errors.Is(err, ErrConflict), errors.Is(err, etag.ErrMismatch):
		return connect.NewError(connect.CodeAborted, err.Error()).WithCause(err)
	case errors.Is(err, fieldmask.ErrImmutable):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrNotImplemented):
		return connect.NewError(connect.CodeUnimplemented, err.Error()).WithCause(err)
	default:
		return connecterr.Internal(ctx, s.logger, "function", err)
	}
}
