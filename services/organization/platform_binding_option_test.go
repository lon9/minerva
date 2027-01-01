package organization

import (
	"context"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/rbac"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	"github.com/lon9/minerva/proto/paas/organization/v1/organizationv1connect"
)

// The option sits behind NewPlatformAuthInterceptor, which puts the verified
// Caller in the context; here a stand-in interceptor does that. A call the
// policy admits reaches the (unimplemented) handler.
func TestPlatformBindingInterceptor_ReadsTheAuthenticatedCallerFromContext(t *testing.T) {
	trusted := func(service string) *caller.Caller {
		return &caller.Caller{Principal: rbac.Principal{ID: "sa-1", Type: rbac.PrincipalServiceAccount}, IsTrustedSystemService: true, ServiceName: service}
	}
	tests := []struct {
		name   string
		caller *caller.Caller
		want   connect.Code
	}{
		{"allowed service reaches the handler", trusted("project"), connect.CodeUnimplemented},
		{"other trusted service is refused", trusted("storage"), connect.CodePermissionDenied},
		{"no authenticated caller fails closed", nil, connect.CodeUnauthenticated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setCaller := func(next connect.ServerFunc) connect.ServerFunc {
				return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
					if tt.caller != nil {
						ctx = withCaller(ctx, *tt.caller)
					}
					return next(ctx, spec, stream)
				}
			}
			server := connect.NewServer(setCaller, PlatformBindingInterceptor())
			organizationv1connect.RegisterOrganizationPlatformAdminServiceHandler(server, organizationv1connect.UnimplementedOrganizationPlatformAdminServiceHandler{})
			client := organizationv1connect.NewOrganizationPlatformAdminServiceClient(connect.NewClient(connectinprocess.New(server)))
			_, err := client.CheckMembership(context.Background(), &organizationv1.CheckMembershipRequest{})
			if got := connect.CodeOf(err); got != tt.want {
				t.Fatalf("code = %v (%v), want %v", got, err, tt.want)
			}
		})
	}
}
