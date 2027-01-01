package application

import (
	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/proto/paas/application/v1/applicationv1connect"
)

// PlatformBindingPolicy binds each ApplicationPlatformService and
// ApplicationPlatformAdminService RPC to the trusted services that call it
// (ADR-0125, IMP-05): iam checks application ownership when it binds a
// workload identity, build mints the GitHub installation token for a source
// fetch, and registry asks which workloads use an image before it deletes one.
// The rest is for platform automation.
func PlatformBindingPolicy() caller.ServiceBindingPolicy {
	return caller.ServiceBindingPolicy{
		Trusted: map[string][]string{
			applicationv1connect.ApplicationPlatformServiceVerifyApplicationOwnershipProcedure:  caller.WithAutomation("iam", "workloadobs"),
			applicationv1connect.ApplicationPlatformServiceVerifyJobOwnershipProcedure:          caller.WithAutomation("iam", "workloadobs"),
			applicationv1connect.ApplicationPlatformServiceMintGitHubInstallationTokenProcedure: caller.WithAutomation("build"),
			applicationv1connect.ApplicationPlatformServiceGetEnvironmentStatusProcedure:        caller.WithAutomation("project"),
			applicationv1connect.ApplicationPlatformServiceSetEnvironmentSuspendedProcedure:     caller.WithAutomation("project"),
			applicationv1connect.ApplicationPlatformServiceFindWorkloadsUsingImageProcedure:     caller.WithAutomation("registry"),
			applicationv1connect.ApplicationPlatformAdminServiceListOrphanedResourcesProcedure:  {caller.PlatformAutomation},
		},
	}
}

// BindingInterceptor is the server interceptor that restricts the callers of this service's platform RPCs; it is passed to connect.NewServer.
func BindingInterceptor() connect.ServerInterceptor {
	return caller.ServiceBindingInterceptor(PlatformBindingPolicy())
}
