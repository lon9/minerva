package admin_test

import (
	"slices"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/lon9/minerva/pkg/caller"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/iam/v1/iamv1connect"
	"github.com/lon9/minerva/services/iam/admin"
)

// procedures lists every RPC of svc as a Connect procedure path, from the
// generated descriptor, so an RPC added to the proto but not to the policy
// fails here.
func procedures(svc protoreflect.ServiceDescriptor) []string {
	methods := svc.Methods()
	out := make([]string, 0, methods.Len())
	for i := 0; i < methods.Len(); i++ {
		out = append(out, "/"+string(svc.FullName())+"/"+string(methods.Get(i).Name()))
	}
	return out
}

func TestPlatformServiceBindingPolicy_ClassifiesEveryRPC(t *testing.T) {
	svc := iamv1.File_paas_iam_v1_iam_platform_admin_proto.Services().ByName("IamPlatformAdminService")
	if svc == nil {
		t.Fatal("IamPlatformAdminService descriptor not found")
	}
	if err := admin.PlatformServiceBindingPolicy().Validate(procedures(svc)); err != nil {
		t.Fatal(err)
	}
}

// The trusted services that call IamPlatformAdminService, from the call
// sites (INV-04): notification (fan-out), project (enablement, deletion
// cascade, owner grant), registry (project agent) and every service that
// grants itself a role at startup.
func TestPlatformServiceBindingPolicy_TrustedCallers(t *testing.T) {
	policy := admin.PlatformServiceBindingPolicy()
	tests := []struct {
		procedure string
		allowed   []string
	}{
		{iamv1connect.IamPlatformAdminServiceListOperatorsProcedure, []string{"notification", "platform-automation"}},
		{iamv1connect.IamPlatformAdminServiceListTrustedSystemServicesProcedure, []string{"notification", "platform-automation"}},
		{iamv1connect.IamPlatformAdminServiceListRegisteredServicesProcedure, []string{"project", "platform-automation"}},
		{iamv1connect.IamPlatformAdminServiceCheckRevokedMcpClientsProcedure, []string{"project"}},
		{iamv1connect.IamPlatformAdminServiceGetTrustedSystemServiceByNameProcedure, []string{"project", "platform-automation"}},
		{iamv1connect.IamPlatformAdminServiceGrantProjectAdminRoleProcedure, []string{"project"}},
		{iamv1connect.IamPlatformAdminServiceResolveProjectAgentProcedure, []string{"registry"}},
		// clusters verify from CI (ADR-0147).
		{iamv1connect.IamPlatformAdminServiceCheckClusterTokenTrustProcedure, []string{"cluster-automation"}},
		{iamv1connect.IamPlatformAdminServiceGrantRoleToServiceGroupProcedure, []string{"*"}},
		{iamv1connect.IamPlatformAdminServiceGrantRoleToProjectAgentProcedure, []string{"*"}},
	}
	for _, tt := range tests {
		got := policy.Trusted[tt.procedure]
		if !slices.Equal(got, tt.allowed) {
			t.Errorf("%s allowed = %v, want %v", tt.procedure, got, tt.allowed)
		}
	}
}

// ADR-0125 opens identity-provider management, catalog registration and
// internal service account creation to platform automation, so they are bound
// to the platform-automation service group and to no other trusted service.
func TestPlatformServiceBindingPolicy_AutomationRPCsAreBoundToPlatformAutomation(t *testing.T) {
	policy := admin.PlatformServiceBindingPolicy()
	for _, proc := range []string{
		iamv1connect.IamPlatformAdminServiceCreateIdentityProviderProcedure,
		iamv1connect.IamPlatformAdminServiceUpdateIdentityProviderProcedure,
		iamv1connect.IamPlatformAdminServiceSetIdentityProviderEnabledProcedure,
		iamv1connect.IamPlatformAdminServiceDeleteIdentityProviderProcedure,
		iamv1connect.IamPlatformAdminServiceListIdentityProvidersProcedure,
		iamv1connect.IamPlatformAdminServiceCreateInternalServiceAccountProcedure,
		iamv1connect.IamPlatformAdminServiceListInternalServiceAccountsProcedure,
		iamv1connect.IamPlatformAdminServiceListProjectServiceAccountsProcedure,
		iamv1connect.IamPlatformAdminServiceRegisterPermissionProcedure,
		iamv1connect.IamPlatformAdminServiceRegisterPredefinedRoleProcedure,
		iamv1connect.IamPlatformAdminServiceInitializeServiceCatalogProcedure,
		iamv1connect.IamPlatformAdminServiceSeedIAMPermissionsProcedure,
		iamv1connect.IamPlatformAdminServiceListAllUsersProcedure,
		iamv1connect.IamPlatformAdminServiceListAccessRequestsProcedure,
	} {
		got := policy.Trusted[proc]
		if len(got) != 1 || got[0] != caller.PlatformAutomation {
			t.Errorf("%s allowed = %v, want only %q", proc, got, caller.PlatformAutomation)
		}
	}
}

// The RPCs that change identity or trust stay with a human Operator
// (ADR-0125 Decision 2): no trusted service reaches them.
func TestPlatformServiceBindingPolicy_IdentityAndTrustChangesAreOperatorOnly(t *testing.T) {
	policy := admin.PlatformServiceBindingPolicy()
	for _, proc := range []string{
		iamv1connect.IamPlatformAdminServiceGrantOperatorProcedure,
		iamv1connect.IamPlatformAdminServiceRevokeOperatorProcedure,
		iamv1connect.IamPlatformAdminServiceRegisterTrustedSystemServiceProcedure,
		iamv1connect.IamPlatformAdminServiceRevokeTrustedSystemServiceProcedure,
		iamv1connect.IamPlatformAdminServiceRotateServiceAccountSecretProcedure,
		iamv1connect.IamPlatformAdminServiceCreateAccessRequestProcedure,
		iamv1connect.IamPlatformAdminServiceWithdrawAccessRequestProcedure,
	} {
		if len(policy.Trusted[proc]) != 0 {
			t.Errorf("%s is open to trusted services %v, want Operator-only", proc, policy.Trusted[proc])
		}
	}
}
