package pubsub_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/caller/bindingtest"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/proto/paas/pubsub/v1/pubsubv1connect"
	"github.com/lon9/minerva/services/pubsub"
)

// The callers come from the call sites (IMP-05): see PlatformBindingPolicy.
func TestPlatformBindingPolicy(t *testing.T) {
	bindingtest.Verify(t, pubsub.PlatformBindingPolicy(), caller.Procedures(pubsubv1.File_paas_pubsub_v1_pubsub_platform_proto.Services().ByName("PubSubPlatformAdminService")), map[string][]string{
		pubsubv1connect.PubSubPlatformAdminServiceListAllAccountsProcedure: {caller.PlatformAutomation},
		pubsubv1connect.PubSubPlatformAdminServiceSuspendAccountProcedure:  {caller.PlatformAutomation},
		pubsubv1connect.PubSubPlatformAdminServiceResumeAccountProcedure:   {caller.PlatformAutomation},
	})
}
