package usagesource

import (
	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/proto/paas/metering/v1/meteringv1connect"
)

// BindingPolicy binds each UsageSourceService RPC to the one trusted service
// that reads them (ADR-0125, IMP-05): the metering collector. Every service
// that exposes usage (build, registry, database, workloadobs, storage)
// serves the same contract, so the policy is shared.
func BindingPolicy() caller.ServiceBindingPolicy {
	return caller.ServiceBindingPolicy{
		Trusted: map[string][]string{
			meteringv1connect.UsageSourceServiceListSupportedMetersProcedure: caller.WithAutomation("metering"),
			meteringv1connect.UsageSourceServiceGetSnapshotProcedure:         caller.WithAutomation("metering"),
			meteringv1connect.UsageSourceServiceGetIntervalUsageProcedure:    caller.WithAutomation("metering"),
		},
	}
}

// BindingInterceptor is the server interceptor every UsageSourceService server
// passes to connect.NewServer next to its other interceptors.
func BindingInterceptor() connect.ServerInterceptor {
	return caller.ServiceBindingInterceptor(BindingPolicy())
}
