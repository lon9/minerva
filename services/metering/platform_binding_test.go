package metering_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/caller/bindingtest"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
	"github.com/lon9/minerva/proto/paas/metering/v1/meteringv1connect"
	"github.com/lon9/minerva/services/metering"
)

// The callers come from the call sites (IMP-05): see PlatformBindingPolicy.
func TestPlatformBindingPolicy(t *testing.T) {
	bindingtest.Verify(t, metering.PlatformBindingPolicy(), caller.Procedures(meteringv1.File_paas_metering_v1_metering_platform_admin_proto.Services().ByName("MeteringPlatformAdminService")), map[string][]string{
		meteringv1connect.MeteringPlatformAdminServiceGetOrganizationUsageProcedure:    {caller.PlatformAutomation},
		meteringv1connect.MeteringPlatformAdminServiceListUsageAcrossProjectsProcedure: {caller.PlatformAutomation},
		meteringv1connect.MeteringPlatformAdminServiceExportUsageProcedure:             {caller.PlatformAutomation},
		meteringv1connect.MeteringPlatformAdminServiceGetCollectorStatusProcedure:      {caller.PlatformAutomation},
	})
}
