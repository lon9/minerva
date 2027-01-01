package project

import (
	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/proto/paas/project/v1/projectv1connect"
)

// PlatformBindingPolicy binds each ProjectPlatformAdminService RPC to the
// trusted services that call it (ADR-0125, IMP-05): application, function and
// database reserve quota; application, pubsub, secret, storage and routing check that a
// Task is open before creating what it will own (ADR-0157, ADR-0176); application reports orphans and asks whether a
// Project is deletion reserved (ADR-0121); manifest asks the same before
// publishing a template (ADR-0179); iam resolves
// environment placement and the cluster list for workload identity; ai, metering and
// manifest resolve a Project's organization. The dedicated cluster automation
// lists clusters, changes their state and records verifications (ADR-0147);
// changing a cluster's lines and removing a cluster are for a human Operator
// alone. The rest is for
// platform automation.
func PlatformBindingPolicy() caller.ServiceBindingPolicy {
	return caller.ServiceBindingPolicy{
		Trusted: map[string][]string{
			projectv1connect.ProjectPlatformAdminServiceEnableCoreServicesForInternalProjectProcedure: {caller.PlatformAutomation},
			projectv1connect.ProjectPlatformAdminServiceCheckTaskOpenProcedure:                        {"application", "pubsub", "secret", "storage", "routing", "workspace"},
			projectv1connect.ProjectPlatformAdminServiceGetProjectStateProcedure:                      caller.WithAutomation("application", "manifest"),
			projectv1connect.ProjectPlatformAdminServiceFindMissingResourcesProcedure:                 caller.WithAutomation("application", "storage"),
			projectv1connect.ProjectPlatformAdminServiceGetProjectOrganizationsProcedure:              caller.WithAutomation("ai", "metering", "manifest"),
			projectv1connect.ProjectPlatformAdminServiceGetEnvironmentPlacementProcedure:              caller.WithAutomation("iam"),
			projectv1connect.ProjectPlatformAdminServiceListProjectIdsByOrganizationProcedure:         caller.WithAutomation("iam"),
			projectv1connect.ProjectPlatformAdminServiceListClustersProcedure:                         caller.WithAutomation(caller.ClusterAutomation, "iam"),
			projectv1connect.ProjectPlatformAdminServiceSetClusterStateProcedure:                      {caller.ClusterAutomation},
			projectv1connect.ProjectPlatformAdminServiceRecordClusterVerificationProcedure:            {caller.ClusterAutomation},
			projectv1connect.ProjectPlatformAdminServiceListFiringAlertsProcedure:                     {caller.PlatformAutomation},
			projectv1connect.ProjectPlatformAdminServiceRetryProjectDeletionTaskProcedure:             {caller.PlatformAutomation},
			projectv1connect.ProjectPlatformAdminServiceSkipProjectDeletionTaskProcedure:              {caller.PlatformAutomation},
			projectv1connect.ProjectPlatformAdminServiceGetProjectDeletionProcedure:                   {caller.PlatformAutomation},
			projectv1connect.ProjectPlatformAdminServiceListProjectDeletionsProcedure:                 {caller.PlatformAutomation},
			projectv1connect.ProjectPlatformAdminServiceReserveQuotaProcedure:                         caller.WithAutomation("application", "database", "function", "kv"),
			projectv1connect.ProjectPlatformAdminServiceReconcileQuotaProcedure:                       caller.WithAutomation("application", "database", "function", "kv"),
		},
		OperatorOnly: []string{
			projectv1connect.ProjectPlatformAdminServiceUpdateClusterLimitsProcedure,
			projectv1connect.ProjectPlatformAdminServiceRemoveClusterProcedure,
		},
	}
}

// BindingInterceptor is the server interceptor that restricts the callers of this service's platform RPCs; it is passed to connect.NewServer.
func BindingInterceptor() connect.ServerInterceptor {
	return caller.ServiceBindingInterceptor(PlatformBindingPolicy())
}
