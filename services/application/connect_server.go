package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"connectrpc.com/connect/v2"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/permcheck"
	"github.com/lon9/minerva/pkg/taskowner"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/proto/paas/application/v1/applicationv1connect"
)

// applicationOps is the subset of *Service the Connect handler needs.
type applicationOps interface {
	CreateApplication(ctx context.Context, in CreateInput) (*paasv1beta1.Application, error)
	GetApplication(ctx context.Context, projectID, environmentID, applicationID string) (*paasv1beta1.Application, error)
	ListApplications(ctx context.Context, projectID, environmentID, name string, pageSize int, pageToken string) ([]paasv1beta1.Application, string, error)
	UpdateApplication(ctx context.Context, in UpdateInput) (*paasv1beta1.Application, error)
	RotateWebhookSecret(ctx context.Context, projectID, environmentID, applicationID string) (string, error)
	SetAutoActivate(ctx context.Context, projectID, environmentID string, enabled bool) (bool, error)
	GetAutoActivate(ctx context.Context, projectID, environmentID string) (bool, error)
	SetApplicationSuspended(ctx context.Context, projectID, environmentID, applicationID string, suspended bool) (*paasv1beta1.Application, error)
	DeleteApplication(ctx context.Context, projectID, environmentID, applicationID string) error
}

// Server implements applicationv1connect.ApplicationServiceHandler.
type Server struct {
	ops  applicationOps
	jobs jobOps
	// volumes is nil unless WithVolumes is given.
	volumes volumeOps
	// gitCredentials is nil unless WithGitCredentials is given.
	gitCredentials gitCredentialOps
	// githubApp is nil unless WithGitHubApp is given.
	githubApp githubAppOps
	authz     permcheck.Checker
	audit     auditlog.Recorder
	logger    *slog.Logger
}

var _ applicationv1connect.ApplicationServiceHandler = (*Server)(nil)

// NewServer wires a Server. authz is typically a *pkg/authz.Client (Node Agent
// UDS first, direct IAM Authz as fallback, ADR-0012).
func NewServer(ops applicationOps, authz permcheck.Checker, opts ...ServerOption) *Server {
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
	return permcheck.Require(ctx, s.logger, s.authz, "application", projectID, permissionKey, permcheck.WithDeniedAudit(s.audit))
}

func (s *Server) CreateApplication(ctx context.Context, req *applicationv1.CreateApplicationRequest) (*applicationv1.Application, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionApplicationsCreate); err != nil {
		return nil, err
	}
	if len(req.GetVolumes()) > 0 {
		if err := s.requireMountPermission(ctx, req.GetProjectId()); err != nil {
			return nil, err
		}
	}
	resources, err := resourcesFromProto(req.GetResources())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	app, err := s.ops.CreateApplication(ctx, CreateInput{
		ProjectID:     req.GetProjectId(),
		EnvironmentID: req.GetEnvironmentId(),
		DisplayName:   req.GetDisplayName(),
		Kind:          kindFromProto(req.GetKind()),
		Name:          req.GetName(),
		Scaling:       scalingFromProto(req.GetScaling()),
		Resources:     resources,
		Volumes:       volumeMountsFromProto(req.GetVolumes()),
		AccessAuth:    accessAuthFromProto(req.GetAccessAuth()),
		RequestID:     req.GetRequestId(),
		Labels:        req.GetLabels(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionApplicationCreate, app.Name, applicationAccessEventMetadata(req.GetEnvironmentId(), app))
	return applicationToProto(app), nil
}

func (s *Server) GetApplication(ctx context.Context, req *applicationv1.GetApplicationRequest) (*applicationv1.Application, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionApplicationsRead); err != nil {
		return nil, err
	}
	app, err := s.ops.GetApplication(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetApplicationId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return applicationToProto(app), nil
}

func (s *Server) ListApplications(ctx context.Context, req *applicationv1.ListApplicationsRequest) (*applicationv1.ListApplicationsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionApplicationsRead); err != nil {
		return nil, err
	}
	apps, next, err := s.ops.ListApplications(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetName(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*applicationv1.Application, len(apps))
	for i := range apps {
		out[i] = applicationToProto(&apps[i])
	}
	return &applicationv1.ListApplicationsResponse{Applications: out, NextPageToken: next}, nil
}

func (s *Server) UpdateApplication(ctx context.Context, req *applicationv1.UpdateApplicationRequest) (*applicationv1.Application, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionApplicationsUpdate); err != nil {
		return nil, err
	}
	if maskNames(req.GetUpdateMask().GetPaths(), "volumes") && len(req.GetResource().GetVolumes()) > 0 {
		if err := s.requireMountPermission(ctx, req.GetProjectId()); err != nil {
			return nil, err
		}
	}
	app, err := s.ops.UpdateApplication(ctx, UpdateInput{
		ProjectID:     req.GetProjectId(),
		EnvironmentID: req.GetEnvironmentId(),
		ApplicationID: req.GetApplicationId(),
		Resource:      req.GetResource(),
		UpdateMask:    req.GetUpdateMask(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionApplicationUpdate, app.Name, applicationAccessEventMetadata(req.GetEnvironmentId(), app))
	return applicationToProto(app), nil
}

// RotateWebhookSecret changes what authenticates pushes that start Builds, so it
// needs the write permission. The secret is never logged or audited.
func (s *Server) RotateWebhookSecret(ctx context.Context, req *applicationv1.RotateWebhookSecretRequest) (*applicationv1.RotateWebhookSecretResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionApplicationsUpdate); err != nil {
		return nil, err
	}
	// Resolved first: after the rotation a failure would leave the old secret
	// dead and the new one unread.
	path, err := webhookPath(ctx, req.GetApplicationId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	secret, err := s.ops.RotateWebhookSecret(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetApplicationId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionApplicationRotateWebhookSecret, req.GetApplicationId(), applicationEventMetadata(req.GetEnvironmentId(), ""))
	return &applicationv1.RotateWebhookSecretResponse{Secret: secret, WebhookPath: path}, nil
}

// SetAutoActivate decides whether a push reaches the running Release without a
// human promote, so it needs the write permission (ADR-0084).
func (s *Server) SetAutoActivate(ctx context.Context, req *applicationv1.SetAutoActivateRequest) (*applicationv1.SetAutoActivateResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionApplicationsUpdate); err != nil {
		return nil, err
	}
	enabled, err := s.ops.SetAutoActivate(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetAutoActivate())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordResourceEvent(ctx, req.GetProjectId(), auditActionEnvironmentSetAutoActivate, auditResourceEnvironment, req.GetEnvironmentId(), autoActivateEventMetadata(enabled))
	return &applicationv1.SetAutoActivateResponse{AutoActivate: enabled}, nil
}

// GetAutoActivate lets a reader see the setting SetAutoActivate changes, so the
// read permission is enough and nothing is audited.
func (s *Server) GetAutoActivate(ctx context.Context, req *applicationv1.GetAutoActivateRequest) (*applicationv1.GetAutoActivateResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionApplicationsRead); err != nil {
		return nil, err
	}
	enabled, err := s.ops.GetAutoActivate(ctx, req.GetProjectId(), req.GetEnvironmentId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &applicationv1.GetAutoActivateResponse{AutoActivate: enabled}, nil
}

// webhookPathPrefix is where application-webhook serves a push (services/application/webhook).
const webhookPathPrefix = "/webhooks/git/"

// webhookPath names the Project's workload cluster, so that the receiver asks
// only that one about an unauthenticated request (CF-22).
func webhookPath(ctx context.Context, applicationID string) (string, error) {
	clusterID, err := kubeclient.ClusterFromContext(ctx)
	if errors.Is(err, kubeclient.ErrNoClusterInContext) || (err == nil && clusterID == "") {
		clusterID, err = kubeclient.DefaultClusterID, nil
	}
	if err != nil {
		return "", fmt.Errorf("application: resolve the webhook's cluster: %w", err)
	}
	return webhookPathPrefix + clusterID + "/" + applicationID, nil
}

// SuspendApplication and ResumeApplication only flip spec.suspended, so they
// need the same permission as UpdateApplication (ADR-0086).
func (s *Server) SuspendApplication(ctx context.Context, req *applicationv1.SuspendApplicationRequest) (*applicationv1.Application, error) {
	return s.setSuspended(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetApplicationId(), true, auditActionApplicationSuspend)
}

func (s *Server) ResumeApplication(ctx context.Context, req *applicationv1.ResumeApplicationRequest) (*applicationv1.Application, error) {
	return s.setSuspended(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetApplicationId(), false, auditActionApplicationResume)
}

func (s *Server) setSuspended(ctx context.Context, projectID, environmentID, applicationID string, suspended bool, auditAction string) (*applicationv1.Application, error) {
	if err := s.requirePermission(ctx, projectID, PermissionApplicationsUpdate); err != nil {
		return nil, err
	}
	app, err := s.ops.SetApplicationSuspended(ctx, projectID, environmentID, applicationID, suspended)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, projectID, auditAction, app.Name, applicationEventMetadata(environmentID, app.Spec.DisplayName))
	return applicationToProto(app), nil
}

func (s *Server) DeleteApplication(ctx context.Context, req *applicationv1.DeleteApplicationRequest) (*applicationv1.DeleteApplicationResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionApplicationsDelete); err != nil {
		return nil, err
	}
	if err := s.ops.DeleteApplication(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetApplicationId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionApplicationDelete, req.GetApplicationId(), applicationEventMetadata(req.GetEnvironmentId(), ""))
	return &applicationv1.DeleteApplicationResponse{}, nil
}

// connectError maps service errors to Connect codes. The text of an unexpected
// error is logged server-side and never returned to the caller.
func (s *Server) connectError(ctx context.Context, err error) error {
	var notReady *envensure.NamespaceNotReadyError
	if refused := taskowner.ConnectError(err); refused != nil {
		return refused
	}
	switch {
	case err == nil:
		return nil
	case errors.As(err, &notReady):
		return connect.NewError(connect.CodeUnavailable, err.Error()).WithCause(err)
	case errors.Is(err, ErrApplicationNotFound), errors.Is(err, ErrJobNotFound), errors.Is(err, ErrVolumeNotFound), errors.Is(err, ErrGitCredentialNotFound), errors.Is(err, ErrBuildNotFound),
		errors.Is(err, ErrGitHubInstallationNotFound), errors.Is(err, envensure.ErrEnvironmentNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrQuotaExceeded):
		return connecterr.WithReason(connect.NewError(connect.CodeResourceExhausted, err.Error()).WithCause(err), connecterr.ReasonQuotaExceeded)
	case errors.Is(err, ErrTooManyRuns), errors.Is(err, ErrTooManyGitCredentials), errors.Is(err, ErrVolumeQuotaExceeded):
		return connect.NewError(connect.CodeResourceExhausted, err.Error()).WithCause(err)
	case errors.Is(err, fieldmask.ErrImmutable):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, etag.ErrMismatch):
		return connect.NewError(connect.CodeAborted, err.Error()).WithCause(err)
	case errors.Is(err, ErrProjectNotActive), errors.Is(err, ErrBuildNotSucceeded), errors.Is(err, ErrGitCredentialInUse), errors.Is(err, ErrGitHubInstallationInUse),
		errors.Is(err, ErrVolumeProtected), errors.Is(err, ErrVolumeInUse):
		return connecterr.WithReason(connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err), connecterr.ReasonStateConflict)
	case errors.Is(err, ErrGitHubNotConfigured), errors.Is(err, ErrGitHubInstallationUnavailable), errors.Is(err, ErrRWXNotEnabled):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrGitHubInstallationForbidden):
		return connect.NewError(connect.CodePermissionDenied, err.Error()).WithCause(err)
	case errors.Is(err, ErrGitHubInstallationTaken), errors.Is(err, ErrNameTaken):
		return connect.NewError(connect.CodeAlreadyExists, err.Error()).WithCause(err)
	case errors.Is(err, ErrGitHubTemporarilyUnavailable):
		return connect.NewError(connect.CodeUnavailable, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvalidArgument), errors.Is(err, etag.ErrRequired):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, ErrWebhookNotConfigured):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrConflict):
		return connect.NewError(connect.CodeAborted, err.Error()).WithCause(err)
	default:
		return connecterr.Internal(ctx, s.logger, "application", err)
	}
}
