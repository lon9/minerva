package usagesource_test

import (
	"testing"

	callerpkg "github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/caller/bindingtest"
	"github.com/lon9/minerva/pkg/usagesource"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
	"github.com/lon9/minerva/proto/paas/metering/v1/meteringv1connect"
)

// The callers come from the call sites (IMP-05): see BindingPolicy.
func TestBindingPolicy(t *testing.T) {
	bindingtest.Verify(t, usagesource.BindingPolicy(), callerpkg.Procedures(meteringv1.File_paas_metering_v1_usage_source_proto.Services().ByName("UsageSourceService")), map[string][]string{
		meteringv1connect.UsageSourceServiceListSupportedMetersProcedure: {"metering", "platform-automation"},
		meteringv1connect.UsageSourceServiceGetSnapshotProcedure:         {"metering", "platform-automation"},
		meteringv1connect.UsageSourceServiceGetIntervalUsageProcedure:    {"metering", "platform-automation"},
	})
}
