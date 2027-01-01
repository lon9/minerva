package ai

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/airepo"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// ProjectOrganizations resolves the Organization that owns a Project.
type ProjectOrganizations interface {
	// ProjectOrganization returns the owning organization id, or "" when the
	// Project is unknown.
	ProjectOrganization(ctx context.Context, projectID string) (string, error)
}

// ConnectServerOption configures optional ConnectServer dependencies.
type ConnectServerOption func(*ConnectServer)

// WithAuditor makes the server record credential operations.
func WithAuditor(a *CredentialAuditor) ConnectServerOption {
	return func(s *ConnectServer) { s.audit = a }
}

// WithProjectOrganizations sets the Project -> Organization resolver that
// GetEffectiveAiCredential needs. Without it that RPC is Unimplemented.
func WithProjectOrganizations(p ProjectOrganizations) ConnectServerOption {
	return func(s *ConnectServer) { s.projects = p }
}

// GetEffectiveAiCredential reports which credential a feature call in the
// project would use (ai-service-design.md 4): the project's own enabled
// credential, else its Organization's enabled one. The operator credential is
// never considered. Only metadata is returned, never key material.
func (s *ConnectServer) GetEffectiveAiCredential(ctx context.Context, req *aiv1.GetEffectiveAiCredentialRequest) (*aiv1.GetEffectiveAiCredentialResponse, error) {
	if s.projects == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "ai: project resolution is not configured")
	}
	projectID := req.GetProjectId()
	if err := s.requirePermission(ctx, projectID, PermissionUse); err != nil {
		return nil, err
	}
	if _, err := uuid.Parse(projectID); err != nil {
		return nil, invalid("project_id must be a UUID")
	}

	row, found, err := s.resolveCredential(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if !found {
		return &aiv1.GetEffectiveAiCredentialResponse{}, nil
	}
	return &aiv1.GetEffectiveAiCredentialResponse{
		Available:   true,
		SourceScope: scopeProto(row.Scope),
		Provider:    providerProto(row.Provider),
		FastModel:   row.FastModel,
		SmartModel:  row.SmartModel,
	}, nil
}

// resolveCredential picks the project's enabled credential, else its
// Organization's. found is false when neither exists; the operator credential
// is never considered.
func (s *ConnectServer) resolveCredential(ctx context.Context, projectID string) (airepo.Credential, bool, error) {
	row, found, err := s.enabledCredential(ctx, airepo.ScopeProject, projectID)
	if err != nil || found {
		return row, found, err
	}
	orgID, err := s.projects.ProjectOrganization(ctx, projectID)
	if err != nil {
		s.logger.ErrorContext(ctx, "ai: project organization lookup failed", "error", err)
		return airepo.Credential{}, false, connect.NewError(connect.CodeUnavailable, "ai: could not resolve the project's organization")
	}
	if orgID == "" {
		return airepo.Credential{}, false, connect.NewError(connect.CodeNotFound, "ai: project not found")
	}
	return s.enabledCredential(ctx, airepo.ScopeOrganization, orgID)
}

// enabledCredential returns the scope's credential only if it is enabled.
func (s *ConnectServer) enabledCredential(ctx context.Context, scope, scopeID string) (airepo.Credential, bool, error) {
	row, err := s.core.store.GetByScope(ctx, scope, scopeID)
	switch {
	case errors.Is(err, airepo.ErrNotFound):
		return airepo.Credential{}, false, nil
	case err != nil:
		return airepo.Credential{}, false, storeError(ctx, s.logger, "resolve credential", err)
	}
	return row, row.Enabled, nil
}

// ProjectPlatformOrganizations resolves Projects through the Project Service's
// platform API (ProjectPlatformAdminService.GetProjectOrganizations).
type ProjectPlatformOrganizations struct {
	rpc projectv1.ProjectPlatformAdminServiceClient
}

// NewProjectPlatformOrganizations wires a ProjectPlatformOrganizations.
func NewProjectPlatformOrganizations(rpc projectv1.ProjectPlatformAdminServiceClient) *ProjectPlatformOrganizations {
	return &ProjectPlatformOrganizations{rpc: rpc}
}

var _ ProjectOrganizations = (*ProjectPlatformOrganizations)(nil)

// ProjectOrganization asks for the single project; an unknown project is
// absent from the response and yields "".
func (p *ProjectPlatformOrganizations) ProjectOrganization(ctx context.Context, projectID string) (string, error) {
	resp, err := p.rpc.GetProjectOrganizations(ctx, &projectv1.GetProjectOrganizationsRequest{ProjectIds: []string{projectID}})
	if err != nil {
		return "", fmt.Errorf("ai: get project organizations: %w", err)
	}
	return resp.GetOrganizationIds()[projectID], nil
}

// maxCachedProjects bounds CachedProjectOrganizations; at the bound the cache
// is dropped wholesale, which only costs a few repeat lookups.
const maxCachedProjects = 10000

// CachedProjectOrganizations caches successful lookups. A Project's
// Organization never changes after creation, so the TTL only bounds memory and
// staleness after a Project is deleted; no invalidation is needed. Unknown
// projects and errors are not cached.
type CachedProjectOrganizations struct {
	inner ProjectOrganizations
	ttl   time.Duration

	mu      sync.Mutex
	entries map[string]cachedOrg
}

type cachedOrg struct {
	orgID   string
	expires time.Time
}

// NewCachedProjectOrganizations wraps inner with a TTL cache.
func NewCachedProjectOrganizations(inner ProjectOrganizations, ttl time.Duration) *CachedProjectOrganizations {
	return &CachedProjectOrganizations{inner: inner, ttl: ttl, entries: map[string]cachedOrg{}}
}

var _ ProjectOrganizations = (*CachedProjectOrganizations)(nil)

func (c *CachedProjectOrganizations) ProjectOrganization(ctx context.Context, projectID string) (string, error) {
	c.mu.Lock()
	e, ok := c.entries[projectID]
	c.mu.Unlock()
	if ok && time.Now().Before(e.expires) {
		return e.orgID, nil
	}
	orgID, err := c.inner.ProjectOrganization(ctx, projectID)
	if err != nil || orgID == "" {
		return orgID, err
	}
	c.mu.Lock()
	if len(c.entries) >= maxCachedProjects {
		c.entries = map[string]cachedOrg{}
	}
	c.entries[projectID] = cachedOrg{orgID: orgID, expires: time.Now().Add(c.ttl)}
	c.mu.Unlock()
	return orgID, nil
}
