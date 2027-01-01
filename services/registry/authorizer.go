package registry

import (
	"context"
	"errors"
	"log/slog"
	"slices"

	"github.com/lon9/minerva/pkg/permcheck"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// Access is one entry of a Docker token's `access` claim.
type Access struct {
	Type    string
	Name    string
	Actions []string
}

// Authorizer turns the scopes a client requested into the actions IAM actually
// allows it (design 4章). It is fail-closed: an invalid scope gets no grant, and
// a failed permission check grants nothing at all (ErrAuthzUnavailable).
type Authorizer struct {
	checker permcheck.Checker
	logger  *slog.Logger
}

// NewAuthorizer wires an Authorizer to IAM's CheckPermission (pkg/authz.Client).
func NewAuthorizer(checker permcheck.Checker, logger *slog.Logger) *Authorizer {
	if logger == nil {
		logger = slog.Default()
	}
	return &Authorizer{checker: checker, logger: logger}
}

// actionPermissions maps a docker action to the permission_key that gates it.
// delete is intentionally unmapped (see ActionPull/ActionPush).
var actionPermissions = map[string]string{
	ActionPull: PermissionRepositoriesRead,
	ActionPush: PermissionRepositoriesWrite,
}

// ErrAuthzUnavailable reports that IAM could not answer a permission check. It
// is not a denial: the handler answers 503 so clients retry and the audit log
// does not record a refusal that never happened (ADR-0012).
var ErrAuthzUnavailable = errors.New("registry: authorization backend unavailable")

// Decision pairs a well-formed scope's request with what was granted, so the
// audit trail records each requested scope on its own (a client may repeat a
// repository with different actions).
type Decision struct {
	Scope  Scope
	Access Access
}

// Authorize returns one Decision per well-formed scope, in request order, with
// Access.Actions limited to those the principal holds the permission for.
// Malformed scopes are dropped: they never reach CheckPermission and their
// attacker-chosen text is not echoed into the signed token, so the client sees
// no grant for them. If IAM cannot answer, it returns ErrAuthzUnavailable.
func (a *Authorizer) Authorize(ctx context.Context, principal rbac.Principal, rawScopes []string) ([]Decision, error) {
	decisions := make([]Decision, 0, len(rawScopes))
	for _, raw := range rawScopes {
		scope, err := ParseScope(raw)
		if err != nil {
			continue
		}
		actions, err := a.allowedActions(ctx, principal, scope)
		if err != nil {
			return nil, err
		}
		decisions = append(decisions, Decision{
			Scope:  scope,
			Access: Access{Type: scopeTypeRepository, Name: scope.ProjectID + "/" + scope.Repository, Actions: actions},
		})
	}
	return decisions, nil
}

// AuthorizePull is the pull path of a Project agent (ADR-0132 5): it grants
// pull, and only pull, on each scope whose repository registry.repositories.read
// IAM allows the agent, in the scope's own Project. There is no shortcut for
// the agent's own Project; that read is an ordinary RoleBinding. push is never
// asked for or granted. Malformed scopes are dropped as in Authorize, and a
// failed check returns ErrAuthzUnavailable.
func (a *Authorizer) AuthorizePull(ctx context.Context, agentProjectID string, rawScopes []string) ([]Decision, error) {
	// The principal id is the agent's own Project id (a uuid, like every
	// role_bindings.principal_id); PROJECT_AGENT is what tells it apart from a
	// User or ServiceAccount. The project-agent:<id> label is for audit only.
	principal := &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_PROJECT_AGENT, PrincipalId: agentProjectID}
	decisions := make([]Decision, 0, len(rawScopes))
	for _, raw := range rawScopes {
		scope, err := ParseScope(raw)
		if err != nil {
			continue
		}
		var actions []string
		if slices.Contains(scope.Actions, ActionPull) {
			ok, err := a.check(ctx, principal, scope.ProjectID, PermissionRepositoriesRead)
			if err != nil {
				return nil, err
			}
			if ok {
				actions = []string{ActionPull}
			}
		}
		decisions = append(decisions, Decision{
			Scope:  scope,
			Access: Access{Type: scopeTypeRepository, Name: scope.ProjectID + "/" + scope.Repository, Actions: actions},
		})
	}
	return decisions, nil
}

func (a *Authorizer) allowedActions(ctx context.Context, principal rbac.Principal, scope Scope) ([]string, error) {
	var allowed []string
	for _, action := range scope.Actions {
		ok, err := a.check(ctx, toIAMPrincipal(principal), scope.ProjectID, actionPermissions[action])
		if err != nil {
			return nil, err
		}
		if ok {
			allowed = append(allowed, action)
		}
	}
	return allowed, nil
}

func (a *Authorizer) check(ctx context.Context, principal *iamv1.Principal, projectID, permissionKey string) (bool, error) {
	resp, err := a.checker.CheckPermission(ctx, &iamv1.CheckPermissionRequest{
		ProjectId: projectID, Principal: principal, PermissionKey: permissionKey,
	})
	if err != nil {
		// The detail stays in the log, never in the response.
		a.logger.ErrorContext(ctx, "registry: check permission failed", "permission", permissionKey, "project_id", projectID, "error", err)
		return false, ErrAuthzUnavailable
	}
	return resp.GetAllowed(), nil
}

func toIAMPrincipal(p rbac.Principal) *iamv1.Principal {
	t := iamv1.PrincipalType_PRINCIPAL_TYPE_USER
	if p.Type == rbac.PrincipalServiceAccount {
		t = iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT
	}
	return &iamv1.Principal{PrincipalType: t, PrincipalId: p.ID}
}
