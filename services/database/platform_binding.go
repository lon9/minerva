package database

import (
	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/proto/paas/database/v1/databasev1connect"
)

// PlatformBindingPolicy binds each DatabasePlatformAdminService RPC to the
// trusted services that call it (ADR-0125, IMP-05). No product service calls
// them; they are for platform automation.
func PlatformBindingPolicy() caller.ServiceBindingPolicy {
	return caller.ServiceBindingPolicy{
		Trusted: map[string][]string{
			databasev1connect.DatabasePlatformAdminServiceListDatabasesAcrossProjectsProcedure: {caller.PlatformAutomation},
			databasev1connect.DatabasePlatformAdminServiceForceStopDatabaseProcedure:           {caller.PlatformAutomation},
		},
	}
}

// BindingInterceptor is the server interceptor that restricts the callers of this service's platform RPCs; it is passed to connect.NewServer.
func BindingInterceptor() connect.ServerInterceptor {
	return caller.ServiceBindingInterceptor(PlatformBindingPolicy())
}
