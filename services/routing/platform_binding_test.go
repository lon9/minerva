package routing_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/caller/bindingtest"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	"github.com/lon9/minerva/proto/paas/routing/v1/routingv1connect"
	"github.com/lon9/minerva/services/routing"
)

// The callers come from the call sites (IMP-05): see PlatformBindingPolicy.
func TestPlatformBindingPolicy(t *testing.T) {
	bindingtest.Verify(t, routing.PlatformBindingPolicy(), caller.Procedures(routingv1.File_paas_routing_v1_routing_platform_proto.Services().ByName("RoutingPlatformAdminService")), map[string][]string{
		routingv1connect.RoutingPlatformAdminServiceListAllCustomDomainsProcedure:     {caller.PlatformAutomation},
		routingv1connect.RoutingPlatformAdminServiceForceReleaseCustomDomainProcedure: {caller.PlatformAutomation},
		routingv1connect.RoutingPlatformAdminServiceBlockHostnameProcedure:            {caller.PlatformAutomation},
		routingv1connect.RoutingPlatformAdminServiceUnblockHostnameProcedure:          {caller.PlatformAutomation},
		routingv1connect.RoutingPlatformAdminServiceListBlockedHostnamesProcedure:     {caller.PlatformAutomation},
	})
}
