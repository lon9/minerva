package admin

import (
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/proto/paas/iam/v1/iamv1connect"
)

// PlatformServiceBindingPolicy binds each IamPlatformAdminService RPC to the
// trusted system services that may call it (ADR-0125, DES-01). It is applied
// as an interceptor in front of the handler; the handler's own guard
// (requireOperator and the like) still runs after it.
//
// An RPC lists the services that really call it, from the call sites
// (notification, project, registry), and caller.PlatformAutomation where
// ADR-0125 opened it to platform automation. Any other trusted service is
// refused, so a compromised service cannot manage login providers, register
// a catalog or mint internal service accounts. The RPCs ADR-0125 keeps with a
// human Operator (identity and trust changes) are OperatorOnly.
//
// Services are named by service group, or by service name when they have no
// group (caller.Caller.ServiceIdentity).
func PlatformServiceBindingPolicy() caller.ServiceBindingPolicy {
	automation := []string{caller.PlatformAutomation}
	withAutomation := func(service string) []string { return []string{service, caller.PlatformAutomation} }

	return caller.ServiceBindingPolicy{
		Trusted: map[string][]string{
			// notification's OPERATOR-scope fan-out.
			iamv1connect.IamPlatformAdminServiceListOperatorsProcedure:             withAutomation("notification"),
			iamv1connect.IamPlatformAdminServiceListTrustedSystemServicesProcedure: withAutomation("notification"),
			// project: service enablement, the deletion cascade and the owner grant.
			iamv1connect.IamPlatformAdminServiceListRegisteredServicesProcedure:        withAutomation("project"),
			iamv1connect.IamPlatformAdminServiceGetTrustedSystemServiceByNameProcedure: withAutomation("project"),
			iamv1connect.IamPlatformAdminServiceGrantProjectAdminRoleProcedure:         {"project"},
			// project closes the Tasks of removed MCP clients (ADR-0169).
			iamv1connect.IamPlatformAdminServiceCheckRevokedMcpClientsProcedure: {"project"},
			// clusters verify, run from CI (ADR-0147).
			iamv1connect.IamPlatformAdminServiceCheckClusterTokenTrustProcedure: {caller.ClusterAutomation},
			// registry resolves the Project agent of an image pull.
			iamv1connect.IamPlatformAdminServiceResolveProjectAgentProcedure: {"registry"},
			// Every service grants itself roles when a Project enables it; the
			// handler fixes the grantee to the caller's own service group.
			iamv1connect.IamPlatformAdminServiceGrantRoleToServiceGroupProcedure: {caller.AnyService},
			iamv1connect.IamPlatformAdminServiceGrantRoleToProjectAgentProcedure: {caller.AnyService},
			// organization removes an excluded member's access from the Organization's Projects (ADR-0139).
			iamv1connect.IamPlatformAdminServiceRemovePrincipalFromOrganizationProcedure: caller.WithAutomation("organization"),

			iamv1connect.IamPlatformAdminServiceCheckUserProcedure: caller.WithAutomation("organization"),

			// project reads whether an enablement has reached authorization.
			iamv1connect.IamPlatformAdminServiceGetAppliedProjectServicesProcedure: {"project"},

			// Opened to automation by ADR-0125; no product service calls them.
			iamv1connect.IamPlatformAdminServiceRegisterPermissionProcedure:           automation,
			iamv1connect.IamPlatformAdminServiceRegisterPredefinedRoleProcedure:       automation,
			iamv1connect.IamPlatformAdminServiceInitializeServiceCatalogProcedure:     automation,
			iamv1connect.IamPlatformAdminServiceSeedIAMPermissionsProcedure:           automation,
			iamv1connect.IamPlatformAdminServiceCreateInternalServiceAccountProcedure: automation,
			iamv1connect.IamPlatformAdminServiceListInternalServiceAccountsProcedure:  automation,
			iamv1connect.IamPlatformAdminServiceListProjectServiceAccountsProcedure:   automation,
			iamv1connect.IamPlatformAdminServiceListAllUsersProcedure:                 automation,
			iamv1connect.IamPlatformAdminServiceListAccessRequestsProcedure:           automation,
			iamv1connect.IamPlatformAdminServiceCreateIdentityProviderProcedure:       automation,
			iamv1connect.IamPlatformAdminServiceUpdateIdentityProviderProcedure:       automation,
			iamv1connect.IamPlatformAdminServiceSetIdentityProviderEnabledProcedure:   automation,
			iamv1connect.IamPlatformAdminServiceDeleteIdentityProviderProcedure:       automation,
			iamv1connect.IamPlatformAdminServiceListIdentityProvidersProcedure:        automation,
		},
		OperatorOnly: []string{
			iamv1connect.IamPlatformAdminServiceWhoAmIProcedure,
			iamv1connect.IamPlatformAdminServiceGrantOperatorProcedure,
			iamv1connect.IamPlatformAdminServiceRevokeOperatorProcedure,
			iamv1connect.IamPlatformAdminServiceDeactivateUserProcedure,
			iamv1connect.IamPlatformAdminServiceReactivateUserProcedure,
			iamv1connect.IamPlatformAdminServiceRegisterTrustedSystemServiceProcedure,
			iamv1connect.IamPlatformAdminServiceRevokeTrustedSystemServiceProcedure,
			iamv1connect.IamPlatformAdminServiceJoinServiceGroupProcedure,
			iamv1connect.IamPlatformAdminServiceLeaveServiceGroupProcedure,
			iamv1connect.IamPlatformAdminServiceSetOperatorNotificationRecipientProcedure,
			iamv1connect.IamPlatformAdminServiceRotateServiceAccountSecretProcedure,
			iamv1connect.IamPlatformAdminServiceCreateAccessRequestProcedure,
			iamv1connect.IamPlatformAdminServiceWithdrawAccessRequestProcedure,
		},
	}
}
