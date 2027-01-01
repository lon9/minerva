package svcoperator

import (
	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// BindingPolicy binds each ServiceOperatorService RPC to the one trusted
// service that calls it (ADR-0125, DES-01): IAM reads the catalog
// (InitializeServiceCatalog), and Project Service drives enablement and the
// deletion cascade. Every cataloged service implements this contract, so a
// compromised service could otherwise ask another to purge a Project's data
// (OnProjectDeleted, CF-05). Operators and non-trusted callers still reach
// the handler, whose own guard decides.
func BindingPolicy() caller.ServiceBindingPolicy {
	return caller.ServiceBindingPolicy{
		Trusted: map[string][]string{
			serviceoperatorv1connect.ServiceOperatorServiceDescribeCatalogProcedure:         {"iam"},
			serviceoperatorv1connect.ServiceOperatorServiceOnProjectServiceEnabledProcedure: {"project"},
			serviceoperatorv1connect.ServiceOperatorServiceOnProjectDeletedProcedure:        {"project"},
			serviceoperatorv1connect.ServiceOperatorServiceOnEnvironmentDeletedProcedure:    {"project"},
			serviceoperatorv1connect.ServiceOperatorServiceOnTaskClosedProcedure:            {"project"},
		},
	}
}

// BindingInterceptor is the server interceptor every ServiceOperatorService
// server passes to connect.NewServer next to its other interceptors.
func BindingInterceptor() connect.ServerInterceptor {
	return caller.ServiceBindingInterceptor(BindingPolicy())
}
