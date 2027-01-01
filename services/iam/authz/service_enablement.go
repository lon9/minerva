package authz

import (
	"context"
	"fmt"

	"github.com/lon9/minerva/pkg/rbac"
)

// DenyReason says why CheckPermissionDecision denied a request (ADR-0100).
type DenyReason int

const (
	// DenyReasonNone accompanies an allowed decision.
	DenyReasonNone DenyReason = iota
	// DenyReasonPermissionDenied means the principal does not hold the
	// permission.
	DenyReasonPermissionDenied
	// DenyReasonServiceNotEnabled means the principal holds the permission, but
	// the OPT_IN service it belongs to is not enabled on the Project.
	DenyReasonServiceNotEnabled
)

// Decision is the outcome of one permission check.
type Decision struct {
	Allowed bool
	Reason  DenyReason
	// ServiceID is the service to enable, set with DenyReasonServiceNotEnabled.
	// It is the registering service, not the permission_key's prefix.
	ServiceID string
}

// enabledServicesGetter is the subset of *repo.ProjectServiceEnablementRepository
// the masking needs. A Project with nothing recorded has enabled no service.
type enabledServicesGetter interface {
	GetEnabled(ctx context.Context, projectID string) ([]string, error)
}

// optInServiceLister lists the registry's OPT_IN services (ADR-0075): the
// services a Project has to enable before using them.
type optInServiceLister interface {
	OptInServices(ctx context.Context) ([]string, error)
}

// WithServiceEnablements makes L3 (cache-miss) resolution drop the permissions
// of every OPT_IN service the Project has not enabled (ADR-0100). The dropped
// permissions are kept apart in the cached entry, so a denial can tell "service
// not enabled" from "permission denied". Without this option nothing is masked.
func WithServiceEnablements(enabled enabledServicesGetter, optIn optInServiceLister) Option {
	return func(s *Service) {
		s.enabledServices = enabled
		s.optInServices = optIn
	}
}

// applyServiceEnablement splits held (the permissions the principal's
// RoleBindings grant, after the Project lifecycle mask) into what it may use
// and what it holds but cannot use because the OPT_IN service is not enabled
// on projectID. It is called only on the L3 path, so the lookup costs one query
// per cache miss, never per authorization check. A failed lookup fails closed.
func (s *Service) applyServiceEnablement(ctx context.Context, projectID string, catalog rbac.Catalog, held rbac.PermissionSet) (rbac.Effective, error) {
	if s.enabledServices == nil || s.optInServices == nil {
		return rbac.Effective{Granted: held}, nil
	}

	optIn, err := s.loadOptInServices(ctx)
	if err != nil {
		return rbac.Effective{}, err
	}
	if len(optIn) == 0 {
		return rbac.Effective{Granted: held}, nil
	}
	enabled, err := s.enabledServices.GetEnabled(ctx, projectID)
	if err != nil {
		return rbac.Effective{}, fmt.Errorf("authz: read enabled services: %w", err)
	}

	isEnabled := make(map[string]bool, len(enabled))
	for _, service := range enabled {
		isEnabled[service] = true
	}
	var disabled []string
	for _, service := range optIn {
		if !isEnabled[service] {
			disabled = append(disabled, service)
		}
	}

	mask := catalog.PermissionSetForServices(disabled)
	return rbac.Effective{
		Granted:         held.Without(mask),
		ServiceDisabled: held.And(mask),
	}, nil
}

// loadOptInServices lists the OPT_IN services from an in-process cache for up
// to catalogTTL, like loadCatalog: service lifecycles change only when a
// service registers, so a few seconds of staleness is acceptable. A failed
// reload never updates optInExpiresAt, so it is retried on the next call.
func (s *Service) loadOptInServices(ctx context.Context) ([]string, error) {
	s.optInMu.Lock()
	defer s.optInMu.Unlock()

	epoch := epochOf(ctx)
	if !s.optInExpiresAt.IsZero() && s.now().Before(s.optInExpiresAt) && epoch <= s.optInEpoch {
		return s.optInCached, nil
	}

	services, err := s.optInServices.OptInServices(ctx)
	if err != nil {
		return nil, fmt.Errorf("authz: list opt-in services: %w", err)
	}
	s.optInCached = services
	s.optInEpoch = max(epoch, s.optInEpoch)
	s.optInExpiresAt = s.now().Add(s.catalogTTL)
	return services, nil
}
