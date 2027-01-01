package organization

import (
	"context"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/tokenverify"
)

// platformCallerContextKey is the unexported context key
// NewPlatformAuthInterceptor stores the authenticated Caller under, for
// PlatformServer's own RPCs to read.
type platformCallerContextKey struct{}

// withCaller attaches c to ctx under platformCallerContextKey.
func withCaller(ctx context.Context, c caller.Caller) context.Context {
	return context.WithValue(ctx, platformCallerContextKey{}, c)
}

// callerFromContext returns the Caller NewPlatformAuthInterceptor
// authenticated the call as. ok is false only if the interceptor did not
// run, which a correctly wired server never allows - PlatformServer's RPCs
// fail closed on that case the same way a missing ForwardAuth header would.
func callerFromContext(ctx context.Context) (caller.Caller, bool) {
	c, ok := ctx.Value(platformCallerContextKey{}).(caller.Caller)
	return c, ok
}

// NewPlatformAuthInterceptor authenticates every OrganizationPlatformAdminService
// call (ADR-0058, ADR-0049 Decision 3). Unlike the public OrganizationService
// (services/organization/server.go, fronted by Traefik's ForwardAuth) this
// listener is dialed directly by IAM Admin/Project Service
// (cmd/organization-admin/main.go's PlatformHTTPAddr "must stay off the
// public Traefik entrypoint") - nothing sets the X-Minerva-Principal-*
// headers pkg/caller.FromHeaders needs, so a handler that called it here
// would always fail closed with "missing X-Minerva-Principal-Id header"
// (the bug this interceptor fixes). Like
// services/audit.NewIngestAuthInterceptor and
// services/notification.NewIngestAuthInterceptor - the same
// "Traefikを経由しないサービス" case ADR-0049 Decision 3 names - it verifies
// the caller's bearer token itself and attaches the resulting Caller to the
// request context for each RPC's own RequireTrustedSystemService check
// (platform_server.go) to read.
//
// It panics on a nil verifier: a server wired without one must not start,
// rather than accept unauthenticated calls.
func NewPlatformAuthInterceptor(verifier caller.IdentityVerifier) connect.ServerInterceptor {
	if verifier == nil {
		panic("organization: NewPlatformAuthInterceptor requires a token verifier")
	}
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			info, ok := connect.CallInfoForServerContext(ctx)
			if !ok {
				return connect.NewError(connect.CodeUnauthenticated, "organization: no call information in the context")
			}
			token, ok := bearerToken(info.RequestHeader())
			if !ok {
				return connect.NewError(connect.CodeUnauthenticated, "organization: missing or malformed bearer token")
			}
			c, err := caller.FromToken(verifier, token)
			if err != nil {
				return err
			}
			return next(withCaller(ctx, c), spec, stream)
		}
	}
}

// bearerToken returns the token of a single "Authorization: Bearer <token>"
// header, mirroring services/audit's/services/notification's
// identically-named gRPC-metadata helper of the same purpose.
func bearerToken(h caller.Headers) (string, bool) {
	return tokenverify.BearerToken(h.Get("Authorization"))
}
