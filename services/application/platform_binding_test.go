package application_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/caller/bindingtest"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/proto/paas/application/v1/applicationv1connect"
	"github.com/lon9/minerva/services/application"
)

// The callers come from the call sites (IMP-05): see PlatformBindingPolicy.
func TestPlatformBindingPolicy(t *testing.T) {
	bindingtest.Verify(t, application.PlatformBindingPolicy(), caller.Procedures(applicationv1.File_paas_application_v1_application_platform_proto.Services().ByName("ApplicationPlatformService"), applicationv1.File_paas_application_v1_application_platform_admin_proto.Services().ByName("ApplicationPlatformAdminService")), map[string][]string{
		applicationv1connect.ApplicationPlatformServiceVerifyApplicationOwnershipProcedure:  {"iam", "workloadobs", "platform-automation"},
		applicationv1connect.ApplicationPlatformServiceVerifyJobOwnershipProcedure:          {"iam", "workloadobs", "platform-automation"},
		applicationv1connect.ApplicationPlatformServiceMintGitHubInstallationTokenProcedure: {"build", "platform-automation"},
		applicationv1connect.ApplicationPlatformServiceGetEnvironmentStatusProcedure:        {"project", "platform-automation"},
		applicationv1connect.ApplicationPlatformServiceSetEnvironmentSuspendedProcedure:     {"project", "platform-automation"},
		applicationv1connect.ApplicationPlatformServiceFindWorkloadsUsingImageProcedure:     {"registry", "platform-automation"},
		applicationv1connect.ApplicationPlatformAdminServiceListOrphanedResourcesProcedure:  {caller.PlatformAutomation},
	})
}
