package admin

import (
	"context"
	"fmt"

	"github.com/lon9/minerva/pkg/connecterr"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/svcgraph"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

// catalogService is the subset of *CatalogService PlatformServer needs:
// RegisterPermission/RegisterPredefinedRole for its own RPCs of the same
// name (moved here from connect_server.go, ADR-0022 - IamAdminService's
// Server no longer touches the permission catalog), plus RegisterCatalog/
// GetRoleByName so a *CatalogService value stored here also satisfies
// SeedIAMPermissions's basicRoleRegistrar parameter and InitializeServiceCatalog
// can register another service's fetched catalog through the same path
// (ADR-0029).
type catalogService interface {
	RegisterPermission(ctx context.Context, service, permissionKey string, tier rbac.Tier) error
	RegisterPredefinedRole(ctx context.Context, name string, permissionKeys []string) (repo.Role, error)
	RegisterCatalog(ctx context.Context, service string, specs []rbac.PermissionSpec, predefinedRoles []rbac.PredefinedRoleSpec) error
	GetRoleByName(ctx context.Context, name string) (repo.Role, error)
	InvalidateOnEnablementChange(ctx context.Context, serviceName, previous, enablement string) error
}

// ServiceOperatorDialer builds a plain-gRPC ServiceOperatorServiceClient for
// endpoint (a trusted_system_services.operator_endpoint value), dialed
// dynamically per InitializeServiceCatalog call - unlike PlatformServer's
// other collaborators, there is no single fixed instance to wire at
// construction time. cmd/iam-admin supplies the real grpc.NewClient-based
// implementation; tests substitute a fake returning a canned client.
type ServiceOperatorDialer func(endpoint string) (serviceoperatorv1.ServiceOperatorServiceClient, error)

// RegisterPermission requires an Operator (ADR-0024): this and every other
// RPC below were originally protected only by ForwardAuth (any logged-in
// minerva user) plus the network boundary (ADR-0022 Decision 1 predates
// ADR-0023's ForwardAuth addition and was never revisited). Now that
// Operator Console makes these one click away, IsOperator guards the whole
// surface uniformly, same as the Operator-management/access-request RPCs
// above.
func (s *PlatformServer) RegisterPermission(ctx context.Context, req *iamv1.RegisterPermissionRequest) (*iamv1.RegisterPermissionResponse, error) {
	if err := s.requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	if err := s.catalog.RegisterPermission(ctx, req.GetService(), req.GetPermissionKey(), tierFromProto(req.GetTier())); err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.RegisterPermissionResponse{}, nil
}

// tierFromProto maps the wire PermissionTier enum to rbac.Tier, defaulting
// an unrecognized/unspecified value to rbac.TierAdmin (fail-closed: an
// under-classified permission_key ends up Admin-only rather than
// accidentally granted to Writer/Reader).
func tierFromProto(t iamv1.PermissionTier) rbac.Tier {
	switch t {
	case iamv1.PermissionTier_PERMISSION_TIER_READER:
		return rbac.TierReader
	case iamv1.PermissionTier_PERMISSION_TIER_WRITER:
		return rbac.TierWriter
	default:
		return rbac.TierAdmin
	}
}

// tierFromServiceOperatorProto mirrors tierFromProto for the
// paas.serviceoperator.v1.PermissionTier enum a DescribeCatalog response
// carries.
func tierFromServiceOperatorProto(t serviceoperatorv1.PermissionTier) rbac.Tier {
	switch t {
	case serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER:
		return rbac.TierReader
	case serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER:
		return rbac.TierWriter
	default:
		return rbac.TierAdmin
	}
}

// InitializeServiceCatalog pulls service_name's own permission/predefined-
// role catalog via its ServiceOperatorService.DescribeCatalog (reached at
// the operator_endpoint it registered in trusted_system_services, ADR-0029)
// and registers it through the same RegisterPermission/RegisterPredefinedRole
// path as SeedIAMPermissions - the standardized replacement for the old
// "cmd/iam-admin imports the other service's Go package" wiring.
func (s *PlatformServer) InitializeServiceCatalog(ctx context.Context, req *iamv1.InitializeServiceCatalogRequest) (*iamv1.InitializeServiceCatalogResponse, error) {
	if err := s.requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	serviceName := req.GetServiceName()
	if serviceName == "" {
		return nil, connect.Errorf(connect.CodeInvalidArgument, "admin: initialize service catalog: service_name must not be empty")
	}

	trusted, err := s.trustedSystemServices.GetByServiceName(ctx, serviceName)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if trusted.OperatorEndpoint == nil || *trusted.OperatorEndpoint == "" {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "admin: service %q has no registered operator_endpoint", serviceName)
	}

	client, err := s.dialServiceOperator(*trusted.OperatorEndpoint)
	if err != nil {
		return nil, connecterr.Cause(connect.CodeUnavailable, fmt.Errorf("admin: dial service operator for %q: %w", serviceName, err))
	}
	resp, err := client.DescribeCatalog(ctx, &serviceoperatorv1.DescribeCatalogRequest{})
	if err != nil {
		return nil, connecterr.Cause(connect.CodeUnavailable, fmt.Errorf("admin: describe catalog for %q: %w", serviceName, err))
	}

	specs := make([]rbac.PermissionSpec, len(resp.GetPermissions()))
	for i, p := range resp.GetPermissions() {
		specs[i] = rbac.PermissionSpec{Key: p.GetKey(), Tier: tierFromServiceOperatorProto(p.GetTier())}
	}
	predefinedRoles := make([]rbac.PredefinedRoleSpec, len(resp.GetPredefinedRoles()))
	for i, r := range resp.GetPredefinedRoles() {
		predefinedRoles[i] = rbac.PredefinedRoleSpec{Name: r.GetName(), PermissionKeys: r.GetPermissionKeys()}
	}

	// The cycle check runs before anything is written so a rejected
	// declaration leaves both the catalog and the lifecycle untouched.
	lifecycle := lifecycleFromProto(resp.GetLifecycle())
	previous, err := s.validateLifecycle(ctx, serviceName, lifecycle)
	if err != nil {
		return nil, err
	}
	if err := s.catalog.RegisterCatalog(ctx, serviceName, specs, predefinedRoles); err != nil {
		return nil, s.connectError(ctx, err)
	}
	if err := s.trustedSystemServices.SetLifecycle(ctx, serviceName, lifecycle); err != nil {
		return nil, s.connectError(ctx, err)
	}
	if err := s.catalog.InvalidateOnEnablementChange(ctx, serviceName, previous.Enablement, lifecycle.Enablement); err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.InitializeServiceCatalogResponse{}, nil
}

func (s *PlatformServer) RegisterPredefinedRole(ctx context.Context, req *iamv1.RegisterPredefinedRoleRequest) (*iamv1.Role, error) {
	if err := s.requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	role, err := s.catalog.RegisterPredefinedRole(ctx, req.GetName(), req.GetPermissionKeys())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return s.roleResponse(ctx, role)
}

func (s *PlatformServer) SeedIAMPermissions(ctx context.Context, req *iamv1.SeedIAMPermissionsRequest) (*iamv1.SeedIAMPermissionsResponse, error) {
	if err := s.requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	adminRole, err := SeedIAMPermissions(ctx, s.catalog)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	catalog, err := loadPermissionCatalog(ctx, s.permissions)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.SeedIAMPermissionsResponse{AdminRole: roleToProto(adminRole, catalog)}, nil
}

// roleResponse mirrors Server's method of the same name (connect_role.go) -
// PlatformServer needs its own copy of the permission_bitmask ->
// permission_keys translation for RegisterPredefinedRole's response, but
// deliberately does not share Server's struct (no authz dependency).
func (s *PlatformServer) roleResponse(ctx context.Context, role repo.Role) (*iamv1.Role, error) {
	catalog, err := loadPermissionCatalog(ctx, s.permissions)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return roleToProto(role, catalog), nil
}

// loadPermissionCatalog loads the current permission_key/bit_index catalog
// (design doc 9), shared by both Connect handler surfaces (IamAdminService's
// Server and IamPlatformAdminService's PlatformServer) that need to
// translate a repo.Role's permission_bitmask back into permission_keys.
func loadPermissionCatalog(ctx context.Context, permissions permissionCatalogReader) (rbac.Catalog, error) {
	entries, err := permissions.List(ctx)
	if err != nil {
		return rbac.Catalog{}, err
	}
	return rbac.NewCatalog(entries)
}

// lifecycleFromProto converts a DescribeCatalog lifecycle declaration to its
// stored form. A missing declaration (a service that predates ADR-0075)
// stores an empty lifecycle: no enablement, no dependencies.
func lifecycleFromProto(spec *serviceoperatorv1.ServiceLifecycleSpec) repo.ServiceLifecycle {
	lifecycle := repo.ServiceLifecycle{HandlesProjectDeletion: spec.GetHandlesProjectDeletion(), GrantableRoles: spec.GetGrantableRoles(), Description: spec.GetDescription()}
	switch spec.GetEnablement() {
	case serviceoperatorv1.Enablement_ENABLEMENT_ALWAYS_ON:
		lifecycle.Enablement = "ALWAYS_ON"
	case serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN:
		lifecycle.Enablement = "OPT_IN"
	}
	for _, d := range spec.GetDependsOn() {
		kind := "HARD"
		switch d.GetKind() {
		case serviceoperatorv1.ServiceDependency_KIND_SOFT:
			kind = "SOFT"
		case serviceoperatorv1.ServiceDependency_KIND_CLEANUP:
			kind = "CLEANUP"
		}
		lifecycle.DependsOn = append(lifecycle.DependsOn, repo.ServiceDependency{ServiceName: d.GetServiceName(), Kind: kind})
	}
	return lifecycle
}

// validateLifecycle rejects a declaration that would introduce a dependency
// cycle over the registered graph, hard and soft edges alike (ADR-0075
// Decision 2/5). Dependencies on services not registered yet are allowed. It
// returns what is registered for serviceName now, zero when nothing is.
func (s *PlatformServer) validateLifecycle(ctx context.Context, serviceName string, lifecycle repo.ServiceLifecycle) (repo.ServiceLifecycle, error) {
	registered, err := s.trustedSystemServices.ListLifecycles(ctx)
	if err != nil {
		return repo.ServiceLifecycle{}, s.connectError(ctx, err)
	}
	var previous repo.ServiceLifecycle
	graph := make(svcgraph.Graph, len(registered)+1)
	for _, r := range registered {
		graph[r.ServiceName] = edgesOf(r.Lifecycle)
		if r.ServiceName == serviceName {
			previous = r.Lifecycle
		}
	}
	graph[serviceName] = edgesOf(lifecycle)
	if err := graph.Validate(); err != nil {
		return repo.ServiceLifecycle{}, connecterr.Cause(connect.CodeFailedPrecondition, fmt.Errorf("admin: initialize service catalog for %q: %w", serviceName, err))
	}
	return previous, nil
}

func edgesOf(lifecycle repo.ServiceLifecycle) []svcgraph.Edge {
	edges := make([]svcgraph.Edge, len(lifecycle.DependsOn))
	for i, d := range lifecycle.DependsOn {
		kind := svcgraph.Hard
		switch d.Kind {
		case "SOFT":
			kind = svcgraph.Soft
		case "CLEANUP":
			kind = svcgraph.Cleanup
		}
		edges[i] = svcgraph.Edge{To: d.ServiceName, Kind: kind}
	}
	return edges
}
