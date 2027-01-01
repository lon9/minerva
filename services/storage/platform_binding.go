package storage

import (
	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/proto/paas/storage/v1/storagev1connect"
)

// PlatformBindingPolicy binds each StoragePlatformAdminService RPC to the
// trusted services that call it (ADR-0125, IMP-05). The system-bucket RPCs
// are self-scoped: the handler fixes the bucket namespace to the caller's own
// service group, so every trusted service may call them (build, database,
// registry and audit do).
func PlatformBindingPolicy() caller.ServiceBindingPolicy {
	return caller.ServiceBindingPolicy{
		Trusted: map[string][]string{
			storagev1connect.StoragePlatformAdminServiceEnsureSystemBucketProcedure:         {caller.AnyService},
			storagev1connect.StoragePlatformAdminServiceGetSystemBucketCredentialsProcedure: {caller.AnyService},
			storagev1connect.StoragePlatformAdminServiceExpireSystemBucketPrefixProcedure:   {caller.AnyService},
			// Reads a tenant bucket: platform automation only, never every trusted service.
			storagev1connect.StoragePlatformAdminServiceGetBucketReadCredentialsProcedure: {caller.PlatformAutomation},
		},
	}
}

// BindingInterceptor is the server interceptor that restricts the callers of this service's platform RPCs; it is passed to connect.NewServer.
func BindingInterceptor() connect.ServerInterceptor {
	return caller.ServiceBindingInterceptor(PlatformBindingPolicy())
}
