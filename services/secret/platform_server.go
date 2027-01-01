package secret

import (
	"context"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/proto/paas/config/v1/configv1connect"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	"github.com/lon9/minerva/proto/paas/secret/v1/secretv1connect"
)

// onBehalfOrigins maps each service that may read a value for a user to the
// operation the user called on it, which an MCP token's scope must allow.
var onBehalfOrigins = map[string]string{
	"config": configv1connect.ConfigServiceCreateConfigRevisionProcedure,
}

// PlatformServer serves SecretPlatformService (ADR-0156). It must stay off the
// public listener.
type PlatformServer struct {
	tenant   *Server
	subjects caller.IdentityVerifier
}

var _ secretv1connect.SecretPlatformServiceHandler = (*PlatformServer)(nil)

// NewPlatformServer reads through tenant, so permission check, rate limit and
// audit record are the ones a direct read gets. subjects verifies the
// forwarded user token.
func NewPlatformServer(tenant *Server, subjects caller.IdentityVerifier) *PlatformServer {
	return &PlatformServer{tenant: tenant, subjects: subjects}
}

// AccessSecretVersionOnBehalf reads one version as the user whose token the
// calling service forwards.
func (p *PlatformServer) AccessSecretVersionOnBehalf(ctx context.Context, req *secretv1.AccessSecretVersionOnBehalfRequest) (*secretv1.AccessSecretVersionResponse, error) {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "secret: no call information in the context")
	}
	c, err := caller.FromHeaders(info.RequestHeader())
	if err != nil {
		return nil, err
	}
	origin, ok := onBehalfOrigins[c.ServiceIdentity()]
	if !ok {
		return nil, connect.NewError(connect.CodePermissionDenied, "secret: only a listed service may read on behalf of a user")
	}
	subjectHeaders, err := caller.SubjectHeaders(p.subjects, origin, info.RequestHeader())
	if err != nil {
		return nil, err
	}
	// The read is authorized and audited as the user whose token was forwarded,
	// never as the calling service (ADR-0156).
	subject, err := caller.FromHeaders(subjectHeaders)
	if err != nil {
		return nil, err
	}
	return p.tenant.access(ctx, subject, req.GetProjectId(), req.GetSecretName(), req.GetVersion(), c.ServiceIdentity())
}

// PlatformBindingPolicy binds each SecretPlatformService RPC to the trusted
// services that call it (ADR-0125).
func PlatformBindingPolicy() caller.ServiceBindingPolicy {
	return caller.ServiceBindingPolicy{
		Trusted: map[string][]string{
			secretv1connect.SecretPlatformServiceAccessSecretVersionOnBehalfProcedure: {"config"},
		},
	}
}

// ValidatePlatformBindingPolicy reports an RPC the policy does not classify.
func ValidatePlatformBindingPolicy() error {
	return PlatformBindingPolicy().Validate(caller.Procedures(
		secretv1.File_paas_secret_v1_secret_platform_proto.Services().ByName("SecretPlatformService")))
}

// PlatformBindingInterceptor is the server interceptor cmd/secret-admin passes
// to the SecretPlatformService server.
func PlatformBindingInterceptor() connect.ServerInterceptor {
	return caller.ServiceBindingInterceptor(PlatformBindingPolicy())
}
