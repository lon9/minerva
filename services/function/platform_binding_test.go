package function_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/caller/bindingtest"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/proto/paas/function/v1/functionv1connect"
	"github.com/lon9/minerva/services/function"
)

// The callers come from the call sites (IMP-05): see PlatformBindingPolicy.
func TestPlatformBindingPolicy(t *testing.T) {
	bindingtest.Verify(t, function.PlatformBindingPolicy(), caller.Procedures(functionv1.File_paas_function_v1_function_platform_proto.Services().ByName("FunctionPlatformService"), functionv1.File_paas_function_v1_function_platform_admin_proto.Services().ByName("FunctionPlatformAdminService")), map[string][]string{
		functionv1connect.FunctionPlatformServiceVerifyFunctionOwnershipProcedure:          {"iam", "workloadobs", "platform-automation"},
		functionv1connect.FunctionPlatformAdminServiceListFunctionsAcrossProjectsProcedure: {caller.PlatformAutomation},
	})
}
