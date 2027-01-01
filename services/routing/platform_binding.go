package routing

import (
	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/proto/paas/routing/v1/routingv1connect"
)

// PlatformBindingPolicy binds each RoutingPlatformAdminService RPC to the
// trusted services that call it (ADR-0125, IMP-05). No product service calls
// them; they are for platform automation.
func PlatformBindingPolicy() caller.ServiceBindingPolicy {
	return caller.ServiceBindingPolicy{
		Trusted: map[string][]string{
			routingv1connect.RoutingPlatformAdminServiceListAllCustomDomainsProcedure:     {caller.PlatformAutomation},
			routingv1connect.RoutingPlatformAdminServiceForceReleaseCustomDomainProcedure: {caller.PlatformAutomation},
			routingv1connect.RoutingPlatformAdminServiceBlockHostnameProcedure:            {caller.PlatformAutomation},
			routingv1connect.RoutingPlatformAdminServiceUnblockHostnameProcedure:          {caller.PlatformAutomation},
			routingv1connect.RoutingPlatformAdminServiceListBlockedHostnamesProcedure:     {caller.PlatformAutomation},
		},
	}
}

// BindingInterceptor is the server interceptor that restricts the callers of this service's platform RPCs; it is passed to connect.NewServer.
func BindingInterceptor() connect.ServerInterceptor {
	return caller.ServiceBindingInterceptor(PlatformBindingPolicy())
}
