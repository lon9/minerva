package project_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/caller/bindingtest"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/proto/paas/project/v1/projectv1connect"
	"github.com/lon9/minerva/services/project"
)

// The callers come from the call sites (IMP-05): see PlatformBindingPolicy.
func TestPlatformBindingPolicy(t *testing.T) {
	bindingtest.Verify(t, project.PlatformBindingPolicy(), caller.Procedures(projectv1.File_paas_project_v1_project_platform_proto.Services().ByName("ProjectPlatformAdminService")), map[string][]string{
		projectv1connect.ProjectPlatformAdminServiceEnableCoreServicesForInternalProjectProcedure: {caller.PlatformAutomation},
		projectv1connect.ProjectPlatformAdminServiceCheckTaskOpenProcedure:                        {"application", "pubsub", "secret", "storage", "routing", "workspace"},
		projectv1connect.ProjectPlatformAdminServiceGetProjectStateProcedure:                      {"application", "manifest", "platform-automation"},
		projectv1connect.ProjectPlatformAdminServiceFindMissingResourcesProcedure:                 {"application", "storage", "platform-automation"},
		projectv1connect.ProjectPlatformAdminServiceGetProjectOrganizationsProcedure:              {"ai", "metering", "manifest", "platform-automation"},
		projectv1connect.ProjectPlatformAdminServiceGetEnvironmentPlacementProcedure:              {"iam", "platform-automation"},
		projectv1connect.ProjectPlatformAdminServiceListProjectIdsByOrganizationProcedure:         {"iam", "platform-automation"},
		projectv1connect.ProjectPlatformAdminServiceListClustersProcedure:                         {"cluster-automation", "iam", "platform-automation"},
		projectv1connect.ProjectPlatformAdminServiceSetClusterStateProcedure:                      {caller.ClusterAutomation},
		projectv1connect.ProjectPlatformAdminServiceRecordClusterVerificationProcedure:            {caller.ClusterAutomation},
		projectv1connect.ProjectPlatformAdminServiceListFiringAlertsProcedure:                     {caller.PlatformAutomation},
		projectv1connect.ProjectPlatformAdminServiceRetryProjectDeletionTaskProcedure:             {caller.PlatformAutomation},
		projectv1connect.ProjectPlatformAdminServiceSkipProjectDeletionTaskProcedure:              {caller.PlatformAutomation},
		projectv1connect.ProjectPlatformAdminServiceGetProjectDeletionProcedure:                   {caller.PlatformAutomation},
		projectv1connect.ProjectPlatformAdminServiceListProjectDeletionsProcedure:                 {caller.PlatformAutomation},
		projectv1connect.ProjectPlatformAdminServiceReserveQuotaProcedure:                         {"application", "database", "function", "kv", "platform-automation"},
		projectv1connect.ProjectPlatformAdminServiceReconcileQuotaProcedure:                       {"application", "database", "function", "kv", "platform-automation"},
	})
}
