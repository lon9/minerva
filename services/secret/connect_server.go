package secret

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	"github.com/lon9/minerva/db/secretrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/permcheck"
	"github.com/lon9/minerva/pkg/resname"
	"github.com/lon9/minerva/pkg/taskowner"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	"github.com/lon9/minerva/proto/paas/secret/v1/secretv1connect"
)

// requestOverheadBytes is the room a request has besides the base64-encoded
// value (the ids, description and labels).
const requestOverheadBytes = 16 << 10

// Server implements secretv1connect.SecretServiceHandler.
type Server struct {
	service *Service
	authz   permcheck.Checker
	audit   auditlog.Recorder
	logger  *slog.Logger
	limiter *Limiter
	// tasks checks the task_id of a create; nil refuses one.
	tasks taskowner.Checker
}

var _ secretv1connect.SecretServiceHandler = (*Server)(nil)

// ServerOption configures optional Server collaborators.
type ServerOption func(*Server)

// WithAuditRecorder records operations and denials. Without it, or with nil,
// nothing is recorded. Recording never changes an RPC's result (ADR-0048).
func WithAuditRecorder(r auditlog.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.audit = r
		}
	}
}

// WithLogger replaces the default logger.
func WithLogger(l *slog.Logger) ServerOption {
	return func(s *Server) { s.logger = l }
}

// WithAccessLimiter replaces the per-principal limit on AccessSecretVersion.
func WithAccessLimiter(l *Limiter) ServerOption {
	return func(s *Server) { s.limiter = l }
}

// WithTaskChecker lets resources be created for a Task (ADR-0157). A nil
// checker refuses a task_id.
func WithTaskChecker(checker taskowner.Checker) ServerOption {
	return func(s *Server) { s.tasks = checker }
}

// NewServer wires a Server. authz is typically a *pkg/authz.Client (ADR-0012).
func NewServer(service *Service, authz permcheck.Checker, opts ...ServerOption) *Server {
	s := &Server{service: service, authz: authz, audit: auditlog.Discard, logger: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	if s.limiter == nil {
		s.limiter = NewLimiter(DefaultAccessRate, DefaultAccessBurst, time.Now)
	}
	return s
}

// HandlerOptions are the connect options every SecretService handler needs: it
// refuses a request much larger than the largest value before decoding it.
func HandlerOptions(limits Limits) []connecthttp.Option {
	return []connecthttp.Option{connecthttp.WithReadMaxBytes(2*limits.MaxValueBytes + requestOverheadBytes)}
}

// requirePermission denies unless the caller holds permissionKey on projectID.
// Every RPC calls it before anything else, so a caller without the permission
// learns nothing about which ids or names exist.
func (s *Server) requirePermission(ctx context.Context, projectID, permissionKey string, opts ...permcheck.Option) error {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return err
	}
	return s.requirePermissionAs(ctx, c, projectID, permissionKey, opts...)
}

// requirePermissionAs is requirePermission for a caller already identified (the
// user a service reads on behalf of).
func (s *Server) requirePermissionAs(ctx context.Context, c caller.Caller, projectID, permissionKey string, opts ...permcheck.Option) error {
	return permcheck.RequireCaller(ctx, s.logger, s.authz, c, "secret", projectID, permissionKey,
		append([]permcheck.Option{permcheck.WithDeniedAudit(s.audit)}, opts...)...)
}

// connectError maps service errors to codes. Anything unexpected is logged and
// returned without detail.
func (s *Server) connectError(ctx context.Context, err error) error {
	if refused := taskowner.ConnectError(err); refused != nil {
		return refused
	}
	code := connect.CodeInternal
	switch {
	case errors.Is(err, ErrInvalidArgument), errors.Is(err, etag.ErrRequired):
		code = connect.CodeInvalidArgument
	case errors.Is(err, secretrepo.ErrNotFound):
		code = connect.CodeNotFound
	case errors.Is(err, secretrepo.ErrNameTaken):
		code = connect.CodeAlreadyExists
	case errors.Is(err, secretrepo.ErrTooManySecrets), errors.Is(err, secretrepo.ErrTooManyVersions):
		code = connect.CodeResourceExhausted
	case errors.Is(err, secretrepo.ErrNoEnabledVersion), errors.Is(err, secretrepo.ErrNotDeleted),
		errors.Is(err, ErrVersionNotEnabled), errors.Is(err, ErrVersionDestroyed), errors.Is(err, fieldmask.ErrImmutable),
		errors.Is(err, secretrepo.ErrProjectDeleted):
		code = connect.CodeFailedPrecondition
	case errors.Is(err, etag.ErrMismatch):
		code = connect.CodeAborted
	case errors.Is(err, context.Canceled):
		code = connect.CodeCanceled
	case errors.Is(err, context.DeadlineExceeded):
		code = connect.CodeDeadlineExceeded
	}
	if code == connect.CodeInternal {
		s.logger.ErrorContext(ctx, "secret: request failed", "error", err)
		return connect.NewError(code, "secret: internal error")
	}
	return connect.NewError(code, "secret: "+strings.TrimPrefix(err.Error(), "secretrepo: "))
}

func (s *Server) CreateSecret(ctx context.Context, req *secretv1.CreateSecretRequest) (*secretv1.Secret, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionSecretsCreate); err != nil {
		return nil, err
	}
	projectID, taskID := req.GetProjectId(), req.GetTaskId()
	// What a Task owns is deleted without anyone asking again, so creating it
	// needs the permission to delete it (ADR-0157).
	if taskID != "" {
		if err := s.requirePermission(ctx, projectID, PermissionSecretsDelete); err != nil {
			return nil, err
		}
	}
	out, err := taskowner.Create(ctx, s.tasks, projectID, taskID,
		func() (secretrepo.Secret, error) {
			return s.service.Create(ctx, projectID, req.GetName(), req.GetDescription(), req.GetLabels(), taskID)
		},
		func(ctx context.Context, out secretrepo.Secret) error {
			_, err := s.service.Delete(ctx, projectID, out.ID)
			return err
		})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.record(ctx, out.ProjectID, auditSecretCreate, out.ID, map[string]string{"name": out.Name})
	return s.service.secretToProto(out), nil
}

func (s *Server) GetSecret(ctx context.Context, req *secretv1.GetSecretRequest) (*secretv1.Secret, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionSecretsRead); err != nil {
		return nil, err
	}
	out, err := s.service.Get(ctx, req.GetProjectId(), req.GetSecretId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return s.service.secretToProto(out), nil
}

func (s *Server) ListSecrets(ctx context.Context, req *secretv1.ListSecretsRequest) (*secretv1.ListSecretsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionSecretsRead); err != nil {
		return nil, err
	}
	secrets, next, err := s.service.List(ctx, req)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*secretv1.Secret, len(secrets))
	for i, it := range secrets {
		out[i] = s.service.secretToProto(it)
	}
	return &secretv1.ListSecretsResponse{Secrets: out, NextPageToken: next}, nil
}

func (s *Server) UpdateSecret(ctx context.Context, req *secretv1.UpdateSecretRequest) (*secretv1.Secret, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionSecretsUpdate); err != nil {
		return nil, err
	}
	out, changed, err := s.service.Update(ctx, req.GetProjectId(), req.GetSecretId(), req.GetResource(), req.GetUpdateMask())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.record(ctx, out.ProjectID, auditSecretUpdate, out.ID, map[string]string{"name": out.Name, "changed_fields": strings.Join(changed, ",")})
	return s.service.secretToProto(out), nil
}

func (s *Server) DeleteSecret(ctx context.Context, req *secretv1.DeleteSecretRequest) (*secretv1.DeleteSecretResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionSecretsDelete); err != nil {
		return nil, err
	}
	out, err := s.service.Delete(ctx, req.GetProjectId(), req.GetSecretId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.record(ctx, out.ProjectID, auditSecretDelete, out.ID, map[string]string{"name": out.Name})
	return &secretv1.DeleteSecretResponse{Secret: s.service.secretToProto(out)}, nil
}

func (s *Server) RestoreSecret(ctx context.Context, req *secretv1.RestoreSecretRequest) (*secretv1.Secret, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionSecretsDelete); err != nil {
		return nil, err
	}
	out, err := s.service.Restore(ctx, req.GetProjectId(), req.GetSecretId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.record(ctx, out.ProjectID, auditSecretRestore, out.ID, map[string]string{"name": out.Name})
	return s.service.secretToProto(out), nil
}

func (s *Server) AddSecretVersion(ctx context.Context, req *secretv1.AddSecretVersionRequest) (*secretv1.SecretVersion, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionVersionsCreate); err != nil {
		return nil, err
	}
	v, project, err := s.service.AddVersion(ctx, req.GetProjectId(), req.GetSecretId(), NewValue(req.GetData()))
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.record(ctx, project, auditVersionAdd, v.SecretID, map[string]string{"version": versionString(v.Number)})
	return versionToProto(project, v), nil
}

func (s *Server) ListSecretVersions(ctx context.Context, req *secretv1.ListSecretVersionsRequest) (*secretv1.ListSecretVersionsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionSecretsRead); err != nil {
		return nil, err
	}
	versions, next, project, err := s.service.ListVersions(ctx, req.GetProjectId(), req.GetSecretId(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*secretv1.SecretVersion, len(versions))
	for i, v := range versions {
		out[i] = versionToProto(project, v)
	}
	return &secretv1.ListSecretVersionsResponse{Versions: out, NextPageToken: next}, nil
}

// setVersionState is the shared body of Enable, Disable and Destroy; each of
// them checks its permission before calling it.
func (s *Server) setVersionState(ctx context.Context, projectID, secretID string, version int32, to, action string) (*secretv1.SecretVersion, error) {
	v, project, err := s.service.SetVersionState(ctx, projectID, secretID, version, to)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.record(ctx, project, action, v.SecretID, map[string]string{"version": versionString(v.Number)})
	return versionToProto(project, v), nil
}

func (s *Server) EnableSecretVersion(ctx context.Context, req *secretv1.EnableSecretVersionRequest) (*secretv1.SecretVersion, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionVersionsUpdate); err != nil {
		return nil, err
	}
	return s.setVersionState(ctx, req.GetProjectId(), req.GetSecretId(), req.GetVersion(), secretrepo.StateEnabled, auditVersionEnable)
}

func (s *Server) DisableSecretVersion(ctx context.Context, req *secretv1.DisableSecretVersionRequest) (*secretv1.SecretVersion, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionVersionsUpdate); err != nil {
		return nil, err
	}
	return s.setVersionState(ctx, req.GetProjectId(), req.GetSecretId(), req.GetVersion(), secretrepo.StateDisabled, auditVersionOff)
}

func (s *Server) DestroySecretVersion(ctx context.Context, req *secretv1.DestroySecretVersionRequest) (*secretv1.SecretVersion, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionVersionsDestroy); err != nil {
		return nil, err
	}
	return s.setVersionState(ctx, req.GetProjectId(), req.GetSecretId(), req.GetVersion(), secretrepo.StateDestroyed, auditVersionDrop)
}

// AccessSecretVersion is, with AccessSecretVersionOnBehalf, the only way to a value.
func (s *Server) AccessSecretVersion(ctx context.Context, req *secretv1.AccessSecretVersionRequest) (*secretv1.AccessSecretVersionResponse, error) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return nil, err
	}
	return s.access(ctx, c, req.GetProjectId(), req.GetSecretName(), req.GetVersion(), "")
}

// access reads one version for the principal c. via is the service reading on
// that principal's behalf, or "" for a direct read.
func (s *Server) access(ctx context.Context, c caller.Caller, projectID, name string, version int32, via string) (*secretv1.AccessSecretVersionResponse, error) {
	// A refusal names what was asked for. Only a well-formed name is copied into
	// the event, since the refused caller chooses it.
	requested := map[string]string{"via": via}
	if resname.Validate(name) == nil {
		requested["name"] = name
		requested["version"] = versionString(max(version, 0))
	}
	if err := s.requirePermissionAs(ctx, c, projectID, PermissionVersionsAccess,
		permcheck.WithDeniedMetadata(metadataJSON(requested))); err != nil {
		return nil, err
	}
	if !s.limiter.Allow(c.Principal.ID) {
		return nil, connect.NewError(connect.CodeResourceExhausted, "secret: too many secret reads; retry later and cache the value")
	}
	got, err := s.service.Access(ctx, projectID, name, version)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordAs(ctx, c, got.ProjectID, auditVersionAccess, got.SecretID,
		map[string]string{"name": name, "version": versionString(got.Version), "via": via})
	if info, ok := connect.CallInfoForServerContext(ctx); ok {
		info.ResponseHeader().Set("Cache-Control", "no-store")
	}
	return &secretv1.AccessSecretVersionResponse{Data: got.Value.Bytes(), Version: got.Version, SecretId: got.SecretID}, nil
}
