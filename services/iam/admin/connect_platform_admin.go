package admin

import (
	"context"
	"log/slog"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/proto/paas/iam/v1/iamv1connect"
)

// PlatformServer implements iamv1connect.IamPlatformAdminServiceHandler
// (ADR-0022): the catalog-registration RPCs (RegisterPermission/
// RegisterPredefinedRole, moved off IamAdminService) plus the four
// bootstrap operations that previously existed only as cmd/iam-admin CLI
// flags. Unlike Server, it deliberately holds no permissionChecker/authz
// dependency at all - this surface's protection is the external
// non-public Ingress/routing boundary it is served on, not CheckPermission
// (ADR-0022 Decision 3).
//
// Its RPCs are split across sibling files by concern, mirroring Server's own
// connect_role.go/connect_group.go/... split: connect_platform_access_request.go,
// connect_platform_operator.go, connect_platform_catalog.go,
// connect_platform_service_account.go, connect_platform_trusted_system_service.go,
// and connect_platform_role_binding.go. This file holds only the struct
// itself, its constructor, and the caller-authorization guards shared across
// every one of those files.
type PlatformServer struct {
	// logger receives the detail of errors connectError does not recognise.
	logger *slog.Logger

	catalog        catalogService
	permissions    permissionCatalogReader
	accounts       platformAccounts
	accessRequests platformAccessRequests
	operators      platformOperators
	// users backs ListAllUsers; nil (Unimplemented) unless WithPlatformUsers is set.
	users platformUsers
	// userDeactivator/sessionRevoker back DeactivateUser and ReactivateUser
	// (ADR-0139); nil (Unimplemented) unless WithPlatformUserDeactivation is set.
	userDeactivator platformUserDeactivator
	sessionRevoker  hydraSessionRevoker
	// organizationAccessRemoval backs RemovePrincipalFromOrganization
	// (ADR-0139); nil (Unimplemented) unless WithPlatformOrganizationAccessRemoval is set.
	organizationAccessRemoval organizationAccessRemoval

	// appliedServices backs GetAppliedProjectServices; nil (Unimplemented)
	// unless WithPlatformAppliedServices is set.
	appliedServices platformAppliedServices

	// revokedMCPClients backs CheckRevokedMcpClients (ADR-0169); nil
	// (Unimplemented) unless WithPlatformRevokedMCPClients is set.
	revokedMCPClients platformRevokedMCPClients

	// projectAgents backs ResolveProjectAgent (ADR-0132); nil (Unimplemented)
	// unless WithPlatformProjectAgents is set.
	projectAgents platformProjectAgents

	// clusterTrust backs CheckClusterTokenTrust (ADR-0147); nil (Unimplemented)
	// unless WithPlatformClusterTrust is set.
	clusterTrust platformClusterTrust

	// trustedSystemServices/roleBindings back the trusted system service
	// registry RPCs and GrantProjectAdminRole/GrantRoleToServiceGroup respectively
	// (ADR-0025, ADR-0098).
	trustedSystemServices platformTrustedSystemServices
	roleBindings          platformRoleBindingCreator

	// serviceGroups backs GrantRoleToServiceGroup (ADR-0098).
	serviceGroups platformServiceGroups

	// identityProviders backs the login IdP management RPCs (ADR-0120); nil
	// (the RPCs return Unimplemented) unless WithPlatformIdentityProviders is set.
	identityProviders platformIdentityProviders

	// dialServiceOperator builds a fresh ServiceOperatorService client per
	// InitializeServiceCatalog call, against whatever operator_endpoint the
	// target service_name is registered under (ADR-0029) - other services'
	// permission/predefined-role catalogs are pulled over the network
	// rather than imported into this binary.
	dialServiceOperator ServiceOperatorDialer

	// internalServiceAccountProjectID mirrors cmd/iam-admin's own fixed
	// placeholder constant of the same purpose (main.go's
	// internalServiceAccountProjectID) - it must stay fixed across calls
	// for CreateInternalServiceAccount's idempotent re-run check to keep
	// finding the same named account under it (ADR-0025 Decision 1,
	// ADR-0026).
	internalServiceAccountProjectID string

	// audit records the RPCs that change a tenant's project (audit-log-design.md
	// 1.1節); auditlog.Discard unless WithPlatformAuditRecorder says otherwise.
	audit auditlog.Recorder

	// notifications publishes the notification events the RPCs hosted here
	// raise (notification_events.go); platformevents.Discard unless
	// WithPlatformNotificationRecorder says otherwise (mirrors Server's own
	// notifications field, connect_server.go).
	notifications platformevents.Recorder
}

// PlatformServer must implement the full generated Connect handler
// interface - this compile-time assertion catches a missing/mismatched RPC
// method immediately rather than only at wiring time in cmd/iam-admin.
var _ iamv1connect.IamPlatformAdminServiceHandler = (*PlatformServer)(nil)

// NewPlatformServer wires a PlatformServer. catalog is typically the same
// *CatalogService cmd/iam-admin's -seed-iam-permissions CLI flag already
// constructs, and accounts the same *ServiceAccountService the four
// bootstrap CLI flags already use directly - PlatformServer's RPC handlers
// are thin translations to/from these same package-level functions/types,
// so CLI flags and RPC handlers stay two entry points into one
// implementation rather than duplicating logic.
func NewPlatformServer(
	catalog catalogService,
	permissions permissionCatalogReader,
	accounts platformAccounts,
	dialServiceOperator ServiceOperatorDialer,
	internalServiceAccountProjectID string,
	accessRequests platformAccessRequests,
	operators platformOperators,
	trustedSystemServices platformTrustedSystemServices,
	roleBindings platformRoleBindingCreator,
	serviceGroups platformServiceGroups,
	opts ...PlatformServerOption,
) *PlatformServer {
	s := &PlatformServer{
		catalog:                         catalog,
		permissions:                     permissions,
		accounts:                        accounts,
		accessRequests:                  accessRequests,
		operators:                       operators,
		trustedSystemServices:           trustedSystemServices,
		roleBindings:                    roleBindings,
		serviceGroups:                   serviceGroups,
		dialServiceOperator:             dialServiceOperator,
		internalServiceAccountProjectID: internalServiceAccountProjectID,
		audit:                           auditlog.Discard,
		notifications:                   platformevents.Discard,
		logger:                          slog.Default(),
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// connectError maps err to a Connect status; see mapConnectError.
func (s *PlatformServer) connectError(ctx context.Context, err error) error {
	return mapConnectError(ctx, s.logger, err)
}

// requireOperator resolves req's caller and denies unless it is a Platform
// Operator (ADR-0023: never CheckPermission, guards this surface's
// Operator-only RPCs). The decision is the caller's operator claim, fixed at
// token issuance (ADR-0049) - IAM is not asked. Unlike WhoAmI - which must
// stay callable by a non-operator so Operator Console can learn "you are
// not an operator" rather than just being denied outright - every other
// Operator-only RPC uses this helper.
func (s *PlatformServer) requireOperator(ctx context.Context) (rbac.Principal, error) {
	c, err := callerFromRequest(ctx)
	if err != nil {
		return rbac.Principal{}, err
	}
	if err := c.RequireOperator(); err != nil {
		return rbac.Principal{}, err
	}
	return c.Principal, nil
}

// requireTrustedSystemService resolves req's caller and denies unless it is
// a ServiceAccount registered in trusted_system_services (ADR-0025
// Decision 3) - GrantProjectAdminRole's and GrantRoleToServiceGroup's guard, decided from the caller's
// trusted_system_service claim (ADR-0049). Unlike requireOperator (a human
// Operator managing the registry), the caller here is the trusted system
// service itself, so a User principal is always rejected.
func (s *PlatformServer) requireTrustedSystemService(ctx context.Context) (rbac.Principal, error) {
	c, err := callerFromRequest(ctx)
	if err != nil {
		return rbac.Principal{}, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return rbac.Principal{}, err
	}
	return c.Principal, nil
}

// requireOperatorOrTrustedSystemService allows either an Operator or any
// registered trusted system service to call - used by
// GetTrustedSystemServiceByName, which both Operator Console (a human) and
// another trusted service (looking up a third service's endpoint) need to
// reach, and by ListOperators, which notification-worker's OPERATOR-scope
// fan-out also needs to reach.
func (s *PlatformServer) requireOperatorOrTrustedSystemService(ctx context.Context) error {
	c, err := callerFromRequest(ctx)
	if err != nil {
		return err
	}
	return c.RequireOperatorOrTrustedSystemService()
}
