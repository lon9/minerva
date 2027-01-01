package manifest

import (
	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/proto/paas/manifest/v1/manifestv1connect"
)

// PlatformBindingPolicy lets no trusted service call
// ManifestPlatformAdminService: a common template reaches every Project, so it
// takes a Platform Operator (ADR-0125, ADR-0179).
func PlatformBindingPolicy() caller.ServiceBindingPolicy {
	return caller.ServiceBindingPolicy{
		OperatorOnly: []string{
			manifestv1connect.ManifestPlatformAdminServiceCreateCommonTemplateProcedure,
			manifestv1connect.ManifestPlatformAdminServiceAddCommonTemplateVersionProcedure,
			manifestv1connect.ManifestPlatformAdminServiceListCommonTemplatesProcedure,
			manifestv1connect.ManifestPlatformAdminServiceGetCommonTemplateProcedure,
			manifestv1connect.ManifestPlatformAdminServiceDeleteCommonTemplateProcedure,
		},
	}
}

// BindingInterceptor restricts the callers of the platform RPCs; it is passed
// to connect.NewServer.
func BindingInterceptor() connect.ServerInterceptor {
	return caller.ServiceBindingInterceptor(PlatformBindingPolicy())
}
