package ai

import (
	"context"
	"errors"
	"log/slog"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/permcheck"
	"github.com/lon9/minerva/pkg/rbac"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/proto/paas/ai/v1/aiv1connect"
)

// OrganizationOwnerRole is the organization_members role allowed to manage an
// Organization's credential (ai-service-design.md 5.2).
const OrganizationOwnerRole = "owner"

// OrganizationRoles looks up a principal's role in an Organization.
type OrganizationRoles interface {
	// OrganizationRole returns "owner" or "member", or "" when principalID is
	// not a member of organizationID.
	OrganizationRole(ctx context.Context, organizationID, principalID string) (string, error)
}

// ConnectServer implements the tenant AiService credential RPCs.
type ConnectServer struct {
	aiv1connect.UnimplementedAiServiceHandler
	core     *CredentialCore
	checker  permcheck.Checker
	roles    OrganizationRoles
	projects ProjectOrganizations
	audit    *CredentialAuditor
	analyzer *Analyzer
	designer *Designer
	chatter  *Chatter
	usage    UsageReader
	now      func() time.Time
	logger   *slog.Logger

	results   ResultStore
	runReader RunReader
	runs      *runGroup
}

var _ aiv1connect.AiServiceHandler = (*ConnectServer)(nil)

// RunReader reads one recorded run.
type RunReader interface {
	Get(ctx context.Context, id string) (airepo.Run, error)
}

var _ RunReader = (*airepo.RunRepository)(nil)

// WithRuns enables AnalyzeFailure, DesignArchitecture and GetAiRun: results
// are kept in results and runs are read back from reader.
func WithRuns(results ResultStore, reader RunReader) ConnectServerOption {
	return func(s *ConnectServer) { s.results, s.runReader = results, reader }
}

// NewConnectServer wires a ConnectServer.
func NewConnectServer(core *CredentialCore, checker permcheck.Checker, roles OrganizationRoles, logger *slog.Logger, opts ...ConnectServerOption) *ConnectServer {
	s := &ConnectServer{core: core, checker: checker, roles: roles, logger: logger, runs: newRunGroup()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// requirePermission is permcheck.Require for the "ai" service plus the
// outcome=denied audit event of ADR-0133. With no auditor configured nothing
// is recorded.
func (s *ConnectServer) requirePermission(ctx context.Context, projectID, permission string) error {
	var opts []permcheck.Option
	if s.audit != nil {
		opts = append(opts, permcheck.WithDeniedAudit(s.audit.rec))
	}
	return permcheck.Require(ctx, s.logger, s.checker, "ai", projectID, permission, opts...)
}

// authorize decides whether the caller may act on the credential scope with
// permission. PROJECT credentials follow the project's RBAC; ORGANIZATION
// credentials are for the Organization's owners only. Any failure of the
// check itself denies (fail-closed).
func (s *ConnectServer) authorize(ctx context.Context, scope, scopeID, permission string) error {
	switch scope {
	case airepo.ScopeProject:
		return s.requirePermission(ctx, scopeID, permission)
	case airepo.ScopeOrganization:
		c, err := caller.FromContext(ctx)
		if err != nil {
			return err
		}
		role, err := s.roles.OrganizationRole(ctx, scopeID, c.Principal.ID)
		if err != nil {
			s.logger.ErrorContext(ctx, "ai: organization role lookup failed, denying", "error", err)
			return connect.NewError(connect.CodePermissionDenied, "ai: organization membership check failed")
		}
		// Only a User acts as an owner: a ServiceAccount can be stored as one, and
		// whoever manages that account would then act for the Organization.
		if role != OrganizationOwnerRole || c.Principal.Type != rbac.PrincipalUser {
			return connect.NewError(connect.CodePermissionDenied, "ai: only organization owners can manage the organization's AI credential")
		}
		return nil
	default:
		return connect.NewError(connect.CodeInvalidArgument, "ai: scope must be ORGANIZATION or PROJECT")
	}
}

// tenantScope maps the request enum to a stored scope. The OPERATOR scope is
// not reachable through AiService.
func tenantScope(s aiv1.AiCredentialScope) (string, error) {
	switch s {
	case aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_ORGANIZATION:
		return airepo.ScopeOrganization, nil
	case aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_PROJECT:
		return airepo.ScopeProject, nil
	default:
		return "", invalid("scope must be ORGANIZATION or PROJECT")
	}
}

// load fetches a credential by id and authorizes the caller for it. An
// operator-scope row is reported as not found: it is not a tenant resource.
// So is a row of a scope the caller may not see, so that a refusal does not
// tell whether the id exists.
func (s *ConnectServer) load(ctx context.Context, id, permission string) (airepo.Credential, error) {
	cur, err := s.core.store.Get(ctx, id)
	if err != nil {
		return airepo.Credential{}, storeError(ctx, s.logger, "get credential", err)
	}
	if cur.Scope == airepo.ScopeOperator {
		return airepo.Credential{}, storeError(ctx, s.logger, "get credential", airepo.ErrNotFound)
	}
	if err := s.authorize(ctx, cur.Scope, cur.ScopeID, permission); err != nil {
		if connect.CodeOf(err) == connect.CodePermissionDenied && !s.seesScope(ctx, cur.Scope, cur.ScopeID) {
			return airepo.Credential{}, storeError(ctx, s.logger, "get credential", airepo.ErrNotFound)
		}
		return airepo.Credential{}, err
	}
	return cur, nil
}

// seesScope reports whether the caller may know that the scope has a
// credential: it can read a Project's, or belongs to the Organization. It
// records no audit event: authorize has already recorded the refusal.
func (s *ConnectServer) seesScope(ctx context.Context, scope, scopeID string) bool {
	if scope == airepo.ScopeProject {
		return permcheck.Require(ctx, s.logger, s.checker, "ai", scopeID, PermissionCredentialsRead) == nil
	}
	c, err := caller.FromContext(ctx)
	if err != nil {
		return false
	}
	role, err := s.roles.OrganizationRole(ctx, scopeID, c.Principal.ID)
	return err == nil && role != ""
}

func (s *ConnectServer) CreateAiCredential(ctx context.Context, req *aiv1.CreateAiCredentialRequest) (*aiv1.AiCredential, error) {
	scope, err := tenantScope(req.GetScope())
	if err != nil {
		return nil, err
	}
	scopeID := req.GetScopeId()
	if err := s.authorize(ctx, scope, scopeID, PermissionCredentialsCreate); err != nil {
		return nil, err
	}
	if _, err := uuid.Parse(scopeID); err != nil {
		return nil, invalid("scope_id must be a UUID")
	}
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	row, err := s.core.create(ctx, s.logger, scope, scopeID, c.Principal.ID, CredentialInput{
		Provider: req.GetProvider(), BaseURL: req.GetBaseUrl(), APIKey: req.GetApiKey(),
		FastModel: req.GetFastModel(), SmartModel: req.GetSmartModel(),
	})
	if err != nil {
		provider, _ := providerName(req.GetProvider())
		s.audit.recordRejectedVerification(ctx, err, credentialEvent{
			Action: auditActionCredentialCreate, Scope: scope, ScopeID: scopeID, Provider: provider,
			FastModel: req.GetFastModel(), SmartModel: req.GetSmartModel(),
		})
		return nil, err
	}
	s.audit.record(ctx, eventFor(auditActionCredentialCreate, auditlog.OutcomeSuccess, row))
	return toProto(row), nil
}

func (s *ConnectServer) UpdateAiCredential(ctx context.Context, req *aiv1.UpdateAiCredentialRequest) (*aiv1.AiCredential, error) {
	cur, err := s.load(ctx, req.GetAiCredentialId(), PermissionCredentialsUpdate)
	if err != nil {
		return nil, err
	}
	in, err := updateInput(cur, req)
	if err != nil {
		return nil, err
	}
	keyChanged := in.APIKey != ""
	row, err := s.core.update(ctx, s.logger, cur, in)
	if err != nil {
		ev := eventFor(auditActionCredentialUpdate, auditlog.OutcomeError, cur)
		ev.KeyChanged = &keyChanged
		s.audit.recordRejectedVerification(ctx, err, ev)
		return nil, err
	}
	ev := eventFor(auditActionCredentialUpdate, auditlog.OutcomeSuccess, row)
	ev.KeyChanged = &keyChanged
	s.audit.record(ctx, ev)
	return toProto(row), nil
}

func (s *ConnectServer) DeleteAiCredential(ctx context.Context, req *aiv1.DeleteAiCredentialRequest) (*aiv1.DeleteAiCredentialResponse, error) {
	cur, err := s.load(ctx, req.GetAiCredentialId(), PermissionCredentialsDelete)
	if err != nil {
		return nil, err
	}
	if err := s.core.store.Delete(ctx, cur.ID); err != nil {
		return nil, storeError(ctx, s.logger, "delete credential", err)
	}
	s.audit.record(ctx, eventFor(auditActionCredentialDelete, auditlog.OutcomeSuccess, cur))
	return &aiv1.DeleteAiCredentialResponse{}, nil
}

func (s *ConnectServer) SetAiCredentialEnabled(ctx context.Context, req *aiv1.SetAiCredentialEnabledRequest) (*aiv1.AiCredential, error) {
	cur, err := s.load(ctx, req.GetAiCredentialId(), PermissionCredentialsUpdate)
	if err != nil {
		return nil, err
	}
	row, err := s.core.store.SetEnabled(ctx, cur.ID, req.GetEnabled())
	if err != nil {
		return nil, storeError(ctx, s.logger, "set credential enabled", err)
	}
	s.audit.record(ctx, eventFor(enabledAction(req.GetEnabled()), auditlog.OutcomeSuccess, row))
	return toProto(row), nil
}

func (s *ConnectServer) VerifyAiCredential(ctx context.Context, req *aiv1.VerifyAiCredentialRequest) (*aiv1.AiCredential, error) {
	cur, err := s.load(ctx, req.GetAiCredentialId(), PermissionCredentialsUpdate)
	if err != nil {
		return nil, err
	}
	row, err := s.core.verifyStored(ctx, s.logger, cur)
	if err != nil {
		return nil, err
	}
	s.audit.record(ctx, verifyEvent(row))
	return toProto(row), nil
}

func (s *ConnectServer) GetAiCredential(ctx context.Context, req *aiv1.GetAiCredentialRequest) (*aiv1.AiCredential, error) {
	cur, err := s.load(ctx, req.GetAiCredentialId(), PermissionCredentialsRead)
	if err != nil {
		return nil, err
	}
	return toProto(cur), nil
}

func (s *ConnectServer) ListAiCredentials(ctx context.Context, req *aiv1.ListAiCredentialsRequest) (*aiv1.ListAiCredentialsResponse, error) {
	scope, err := tenantScope(req.GetScope())
	if err != nil {
		return nil, err
	}
	scopeID := req.GetScopeId()
	if err := s.authorize(ctx, scope, scopeID, PermissionCredentialsRead); err != nil {
		return nil, err
	}
	if _, err := uuid.Parse(scopeID); err != nil {
		return nil, invalid("scope_id must be a UUID")
	}
	resp := &aiv1.ListAiCredentialsResponse{}
	row, err := s.core.store.GetByScope(ctx, scope, scopeID)
	switch {
	case errors.Is(err, airepo.ErrNotFound):
	case err != nil:
		return nil, storeError(ctx, s.logger, "list credentials", err)
	default:
		resp.Credentials = []*aiv1.AiCredential{toProto(row)}
	}
	return resp, nil
}
