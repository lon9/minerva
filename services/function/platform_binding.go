package function

import (
	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/proto/paas/function/v1/functionv1connect"
)

// PlatformBindingPolicy binds each FunctionPlatformService and
// FunctionPlatformAdminService RPC to the trusted services that call it
// (ADR-0125, IMP-05): iam checks function ownership when it binds a workload
// identity. The rest is for platform automation.
func PlatformBindingPolicy() caller.ServiceBindingPolicy {
	return caller.ServiceBindingPolicy{
		Trusted: map[string][]string{
			functionv1connect.FunctionPlatformServiceVerifyFunctionOwnershipProcedure:          caller.WithAutomation("iam", "workloadobs"),
			functionv1connect.FunctionPlatformAdminServiceListFunctionsAcrossProjectsProcedure: {caller.PlatformAutomation},
		},
	}
}

// BindingInterceptor is the server interceptor that restricts the callers of this service's platform RPCs; it is passed to connect.NewServer.
func BindingInterceptor() connect.ServerInterceptor {
	return caller.ServiceBindingInterceptor(PlatformBindingPolicy())
}
