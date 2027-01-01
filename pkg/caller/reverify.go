package caller

import (
	"context"
	"fmt"

	"github.com/lon9/minerva/pkg/connecterr"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/mcpaccess"
	"github.com/lon9/minerva/pkg/tokenverify"
)

// Reverify checks that the principal and status headers of h (ForwardAuth's
// X-Minerva-Principal-*) agree with the bearer token the request carries,
// verified here rather than trusted (ADR-0141 Decision 3, IMP-69).
//
// A listener whose authorization rests on the caller's status (Platform
// Operator, trusted system service) is reachable from pods in the cluster as
// well as through Traefik. Without this check a pod that reaches the service
// directly can write the headers itself and claim any status. The token is
// signed by IAM, so a forged header cannot be backed by one. Any mismatch,
// a missing token included, is CodeUnauthenticated: a request that came
// through ForwardAuth always carries both and they always agree.
//
// Handlers keep reading the headers (FromHeaders); this only proves the
// headers were not made up.
func Reverify(v IdentityVerifier, procedure string, h Headers) error {
	token, ok := tokenverify.BearerToken(h.Get("Authorization"))
	if !ok {
		return connect.NewError(connect.CodeUnauthenticated, "caller: missing or malformed bearer token")
	}
	identity, err := v.VerifyIdentity(token)
	if err != nil {
		return connecterr.Cause(connect.CodeUnauthenticated, fmt.Errorf("caller: verify token: %w", err))
	}
	if identity.MCP && !mcpaccess.Allows(procedure, identity.Scopes) {
		return connect.NewError(connect.CodePermissionDenied, "caller: the MCP token's scope does not allow this call")
	}
	fromToken := callerFromIdentity(identity)
	fromHeaders, err := FromHeaders(h)
	if err != nil {
		return err
	}
	if !sameStatus(fromToken, fromHeaders) {
		return connect.NewError(connect.CodeUnauthenticated, "caller: principal headers do not match the bearer token")
	}
	return nil
}

// sameStatus compares everything a guard decides on. ClientID is left out: it
// grants nothing (see Caller.ClientID).
func sameStatus(a, b Caller) bool {
	return a.Principal == b.Principal &&
		a.IsOperator == b.IsOperator &&
		a.IsTrustedSystemService == b.IsTrustedSystemService &&
		a.ServiceName == b.ServiceName &&
		a.ServiceGroup == b.ServiceGroup
}

// ReverifyInterceptor applies Reverify in front of every RPC of a server,
// streaming ones included. It panics on a nil verifier: a listener wired
// without one must not start rather than accept forged headers.
func ReverifyInterceptor(v IdentityVerifier) connect.ServerInterceptor {
	if v == nil {
		panic("caller: ReverifyInterceptor requires a token verifier")
	}
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			info, ok := connect.CallInfoForServerContext(ctx)
			if !ok {
				return connect.NewError(connect.CodeUnauthenticated, "caller: no call information in the context")
			}
			if err := Reverify(v, spec.Procedure, info.RequestHeader()); err != nil {
				return err
			}
			return next(ctx, spec, stream)
		}
	}
}
