package organization

import (
	"context"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/proto/paas/organization/v1/organizationv1connect"
)

// PlatformBindingPolicy binds each OrganizationPlatformAdminService RPC to
// the trusted services that call it (ADR-0125, IMP-05): iam, project, ai, metering and manifest
// check membership, project lists a principal's organizations, and iam lists
// members and enrolls the first platform owner.
func PlatformBindingPolicy() caller.ServiceBindingPolicy {
	return caller.ServiceBindingPolicy{
		Trusted: map[string][]string{
			organizationv1connect.OrganizationPlatformAdminServiceCheckMembershipProcedure:                      caller.WithAutomation("iam", "project", "ai", "metering", "manifest"),
			organizationv1connect.OrganizationPlatformAdminServiceListOrganizationIDsForPrincipalProcedure:      caller.WithAutomation("project"),
			organizationv1connect.OrganizationPlatformAdminServiceListMemberPrincipalIDsProcedure:               caller.WithAutomation("iam"),
			organizationv1connect.OrganizationPlatformAdminServiceEnsurePlatformOrganizationMembershipProcedure: caller.WithAutomation("iam"),
		},
	}
}

// PlatformBindingInterceptor is the server interceptor cmd/organization-admin
// passes to connect.NewServer after NewPlatformAuthInterceptor. This listener
// has no ForwardAuth in front of it, so the policy reads the Caller that
// interceptor authenticated from the context, not the principal headers. A
// call that reaches it without one fails closed.
func PlatformBindingInterceptor() connect.ServerInterceptor {
	policy := PlatformBindingPolicy()
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			c, ok := callerFromContext(ctx)
			if !ok {
				return connect.NewError(connect.CodeUnauthenticated, "organization: caller not authenticated")
			}
			if err := policy.AdmitCaller(spec.Procedure, c); err != nil {
				return err
			}
			return next(ctx, spec, stream)
		}
	}
}
