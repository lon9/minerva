package organization_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/caller/bindingtest"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	"github.com/lon9/minerva/proto/paas/organization/v1/organizationv1connect"
	"github.com/lon9/minerva/services/organization"
)

// The callers come from the call sites (IMP-05): see PlatformBindingPolicy.
func TestPlatformBindingPolicy(t *testing.T) {
	bindingtest.Verify(t, organization.PlatformBindingPolicy(), caller.Procedures(organizationv1.File_paas_organization_v1_organization_platform_proto.Services().ByName("OrganizationPlatformAdminService")), map[string][]string{
		organizationv1connect.OrganizationPlatformAdminServiceCheckMembershipProcedure:                      {"iam", "project", "ai", "metering", "manifest", "platform-automation"},
		organizationv1connect.OrganizationPlatformAdminServiceListOrganizationIDsForPrincipalProcedure:      {"project", "platform-automation"},
		organizationv1connect.OrganizationPlatformAdminServiceListMemberPrincipalIDsProcedure:               {"iam", "platform-automation"},
		organizationv1connect.OrganizationPlatformAdminServiceEnsurePlatformOrganizationMembershipProcedure: {"iam", "platform-automation"},
	})
}
