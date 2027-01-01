package project

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/svcgraph"
)

// serviceEnablementRepo is the subset of *projectrepo.ServiceEnablementRepository
// ServiceEnablementService needs.
type serviceEnablementRepo interface {
	Create(ctx context.Context, projectID, serviceName, enabledBy string) (projectrepo.ServiceEnablement, error)
	Delete(ctx context.Context, projectID, serviceName string) error
	ListByProject(ctx context.Context, projectID string) ([]projectrepo.ServiceEnablement, error)
}

// TrustedServiceEndpointResolver resolves serviceName's registered
// operator_endpoint (ADR-0029/0030's "service name -> endpoint" registry -
// IAM's trusted_system_services, queried via GetTrustedSystemServiceByName).
type TrustedServiceEndpointResolver interface {
	ResolveEndpoint(ctx context.Context, serviceName string) (string, error)
}

// ServiceOperatorNotifier calls the target service's own
// ServiceOperatorService.OnProjectServiceEnabled at endpoint (ADR-0030) -
// hides the dynamic per-endpoint gRPC dial and proto details behind a single
// domain method, the same role OwnerRoleGranter plays for
// GrantProjectAdminRole.
type ServiceOperatorNotifier interface {
	NotifyProjectServiceEnabled(ctx context.Context, endpoint, projectID string) error
}

// RegisteredService is one registry entry with its self-declared lifecycle
// (ADR-0075): OptIn is false for ALWAYS_ON services.
type RegisteredService struct {
	Name string
	// Endpoint is the service's operator_endpoint (empty if none registered).
	Endpoint string
	OptIn    bool
	// Description is the service's own one-line summary of what it does.
	Description string
	// HandlesProjectDeletion: the service implements OnProjectDeleted.
	HandlesProjectDeletion bool
	DependsOn              []svcgraph.Edge
}

// ServiceRegistry lists the registered services with their lifecycle
// declarations (IAM's ListRegisteredServices).
type ServiceRegistry interface {
	ListRegisteredServices(ctx context.Context) ([]RegisteredService, error)
}

// DependentServicesError is returned by DisableService while enabled services
// still hard-depend on the one being disabled (ADR-0075 Decision 4).
type DependentServicesError struct {
	Service    string
	Dependents []string
}

func (e *DependentServicesError) Error() string {
	return fmt.Sprintf("project: cannot disable service %q: enabled services depend on it: %s", e.Service, strings.Join(e.Dependents, ", "))
}

// ServiceEnablementService implements ProjectService's
// EnableService/DisableService/ListEnabledServices RPCs (ADR-0030).
type ServiceEnablementService struct {
	enablements serviceEnablementRepo
	endpoints   TrustedServiceEndpointResolver
	notifier    ServiceOperatorNotifier
	registry    ServiceRegistry
}

// ServiceEnablementOption configures optional ServiceEnablementService collaborators.
type ServiceEnablementOption func(*ServiceEnablementService)

// WithServiceRegistry makes Enable/DisableService check the dependency graph
// (ADR-0075 Decision 4). Without it no dependency checks are applied.
func WithServiceRegistry(registry ServiceRegistry) ServiceEnablementOption {
	return func(s *ServiceEnablementService) { s.registry = registry }
}

func NewServiceEnablementService(enablements serviceEnablementRepo, endpoints TrustedServiceEndpointResolver, notifier ServiceOperatorNotifier, opts ...ServiceEnablementOption) *ServiceEnablementService {
	s := &ServiceEnablementService{enablements: enablements, endpoints: endpoints, notifier: notifier}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// graphAndEnabled loads the registry graph, the OPT_IN service set and the
// project's currently enabled services.
func (s *ServiceEnablementService) graphAndEnabled(ctx context.Context, projectID string) (graph svcgraph.Graph, optIn, enabled map[string]bool, err error) {
	registered, err := s.registry.ListRegisteredServices(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("project: list registered services: %w", err)
	}
	current, err := s.enablements.ListByProject(ctx, projectID)
	if err != nil {
		return nil, nil, nil, err
	}
	graph = make(svcgraph.Graph, len(registered))
	optIn = map[string]bool{}
	for _, r := range registered {
		graph[r.Name] = r.DependsOn
		optIn[r.Name] = r.OptIn
	}
	enabled = make(map[string]bool, len(current))
	for _, e := range current {
		enabled[e.ServiceName] = true
	}
	return graph, optIn, enabled, nil
}

// EnableService first enables the target's missing OPT_IN hard dependencies,
// dependencies first (ADR-0075 Decision 4), then the target itself. Each step
// resolves the service's operator_endpoint, records the enablement, then
// notifies the service so it can self-grant its service group a RoleBinding via
// IAM's GrantRoleToServiceGroup (ADR-0025's originally intended "the service itself
// takes what it needs" pattern). If any step fails, every enablement this call
// created is compensated away (deleted, newest first) - same "direct grant,
// rollback on failure" shape as project_service.go's
// CreateProject/OwnerRoleGranter. The returned enablement is the target's.
func (s *ServiceEnablementService) EnableService(ctx context.Context, projectID, serviceName, enabledBy string) (projectrepo.ServiceEnablement, error) {
	plan := []string{serviceName}
	if s.registry != nil {
		graph, optIn, enabled, err := s.graphAndEnabled(ctx, projectID)
		if err != nil {
			return projectrepo.ServiceEnablement{}, err
		}
		order, err := graph.EnableOrder(serviceName, optIn, enabled)
		if err != nil {
			return projectrepo.ServiceEnablement{}, fmt.Errorf("project: enable service %q: %w", serviceName, err)
		}
		plan = order
		if enabled[serviceName] {
			plan = append(plan, serviceName) // let Create report the duplicate as before
		}
	}

	var created []string
	var target projectrepo.ServiceEnablement
	for _, name := range plan {
		e, err := s.enableOne(ctx, projectID, name, enabledBy)
		if err != nil {
			return projectrepo.ServiceEnablement{}, s.rollback(ctx, projectID, created, err)
		}
		if name != serviceName {
			created = append(created, name)
		} else {
			target = e
		}
	}
	return target, nil
}

// enableOne resolves name's endpoint, records the enablement and notifies the
// service, compensating its own enablement record if the notification fails.
func (s *ServiceEnablementService) enableOne(ctx context.Context, projectID, name, enabledBy string) (projectrepo.ServiceEnablement, error) {
	endpoint, err := s.endpoints.ResolveEndpoint(ctx, name)
	if err != nil {
		return projectrepo.ServiceEnablement{}, fmt.Errorf("project: resolve endpoint for service %q: %w", name, err)
	}

	enablement, err := s.enablements.Create(ctx, projectID, name, enabledBy)
	if err != nil {
		return projectrepo.ServiceEnablement{}, err
	}

	if err := s.notifier.NotifyProjectServiceEnabled(ctx, endpoint, projectID); err != nil {
		if delErr := s.enablements.Delete(ctx, projectID, name); delErr != nil {
			return projectrepo.ServiceEnablement{}, fmt.Errorf("project: notify service %q enabled for project %s failed (%w) and compensating delete also failed: %w", name, projectID, err, delErr)
		}
		return projectrepo.ServiceEnablement{}, fmt.Errorf("project: notify service %q enabled for project %s: %w", name, projectID, err)
	}
	return enablement, nil
}

// rollback deletes the enablements a failed EnableService already completed,
// newest first, and returns cause (joined with any delete failure).
func (s *ServiceEnablementService) rollback(ctx context.Context, projectID string, created []string, cause error) error {
	for _, c := range slices.Backward(created) {
		if err := s.enablements.Delete(ctx, projectID, c); err != nil {
			cause = fmt.Errorf("%w; compensating delete of %q also failed: %w", cause, c, err)
		}
	}
	return cause
}

// DisableService only deletes the enablement record - the RoleBinding
// granted at enable time is never automatically revoked (ADR-0030, Google
// Cloud-compatible: disabling an API does not retroactively strip existing
// IAM bindings).
//
// With a registry, disabling is refused while any enabled service hard-depends
// on serviceName (ADR-0075 Decision 4; no force option).
func (s *ServiceEnablementService) DisableService(ctx context.Context, projectID, serviceName string) error {
	if s.registry != nil {
		graph, _, enabled, err := s.graphAndEnabled(ctx, projectID)
		if err != nil {
			return err
		}
		if dependents := graph.BlockingDependents(serviceName, enabled); len(dependents) > 0 {
			return &DependentServicesError{Service: serviceName, Dependents: dependents}
		}
	}
	return s.enablements.Delete(ctx, projectID, serviceName)
}

func (s *ServiceEnablementService) ListEnabledServices(ctx context.Context, projectID string) ([]projectrepo.ServiceEnablement, error) {
	return s.enablements.ListByProject(ctx, projectID)
}

// AvailableService is one service a Project can enable, as the service itself
// declared it: the tenant-facing view of a RegisteredService, without the
// operator endpoint or any other internal field.
type AvailableService struct {
	Name        string
	Description string
	// Required are the enableable services this one hard-depends on
	// (EnableService enables them automatically); Optional the ones it
	// soft-depends on. Always-on services are not listed in either.
	Required []string
	Optional []string
}

// ListAvailableServices returns the OPT_IN services from the registry, in
// registry order, and the names of the ALWAYS_ON ones. A dependency is listed only if it is itself OPT_IN: the
// ALWAYS_ON ones (every service hard-depends on iam) are never something the
// Project enables, so naming them would only add noise.
func (s *ServiceEnablementService) ListAvailableServices(ctx context.Context) ([]AvailableService, []string, error) {
	if s.registry == nil {
		return nil, nil, errors.New("project: no service registry configured")
	}
	registered, err := s.registry.ListRegisteredServices(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("project: list registered services: %w", err)
	}
	optIn := make(map[string]bool, len(registered))
	for _, r := range registered {
		optIn[r.Name] = r.OptIn
	}
	var out []AvailableService
	var alwaysOn []string
	for _, r := range registered {
		if !r.OptIn {
			alwaysOn = append(alwaysOn, r.Name)
			continue
		}
		available := AvailableService{Name: r.Name, Description: r.Description}
		for _, edge := range r.DependsOn {
			if !optIn[edge.To] {
				continue
			}
			if edge.Kind == svcgraph.Hard {
				available.Required = append(available.Required, edge.To)
			} else {
				available.Optional = append(available.Optional, edge.To)
			}
		}
		out = append(out, available)
	}
	return out, alwaysOn, nil
}
