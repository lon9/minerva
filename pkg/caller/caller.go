// Package caller identifies who is calling a service and whether that caller
// holds a platform-level status (ADR-0049): being a Platform Operator, or a
// registered trusted system service. It is the one place that turns
// ForwardAuth's headers - or a bearer token verified directly, for services
// Traefik does not front - into a Caller, and the one place that decides
// whether a Caller may call an Operator-only or trusted-service-only RPC.
//
// The decision is made from the Caller alone, with no call to IAM: the
// status was fixed when the access token was issued. This is not tenant
// authorization; that stays a per-request CheckPermission (ADR-0049
// Decision 1).
package caller

import (
	"context"
	"fmt"

	"github.com/lon9/minerva/pkg/connecterr"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/tokenverify"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// headerTrue is the only value of a status header that grants the status;
// anything else, an absent header included, means false.
const headerTrue = "true"

// Caller is the authenticated caller of a request.
type Caller struct {
	Principal rbac.Principal
	// IsOperator is true only for a user principal that is a Platform
	// Operator.
	IsOperator bool
	// IsTrustedSystemService is true only for a service account principal
	// that is a registered trusted system service.
	IsTrustedSystemService bool
	// ServiceName is the trusted service's registered name, set only
	// together with IsTrustedSystemService: a tenant can name its own
	// service account anything, so the name alone proves nothing.
	ServiceName string
	// ServiceGroup is the verified service group of a trusted service
	// account (ADR-0098), set only together with IsTrustedSystemService.
	// Per-cluster accounts of one service share it.
	ServiceGroup string
	// ClientID is the OAuth2 client the caller's token was issued to (the Web
	// Console, the CLI, the MCP Adapter's client...), or "" if it has none.
	// It names the application that acted, not the principal, and grants
	// nothing: no guard here looks at it.
	ClientID string
}

// Headers is the read side of a header map: http.Header and *connect.Header
// both satisfy it, so the helpers here serve a handler (which reads the call's
// headers from its context) and a plain net/http caller alike.
type Headers interface {
	Get(key string) string
}

// noHeaders is what RequestHeaders returns for a context that belongs to no
// call: it carries nothing, so every identity built from it fails closed.
type noHeaders struct{}

func (noHeaders) Get(string) string { return "" }

// RequestHeaders returns the request headers of ctx's RPC. A context that
// carries no call yields headers with no values, so reading a principal from
// them is refused rather than dereferencing a call that is not there.
func RequestHeaders(ctx context.Context) Headers {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return noHeaders{}
	}
	return info.RequestHeader()
}

// FromContext builds a Caller from the request headers of the RPC ctx belongs
// to. A context that carries no call (one a handler did not receive from the
// server) is CodeUnauthenticated: there is nothing to build an identity from,
// and there is deliberately no way to inject one.
func FromContext(ctx context.Context) (Caller, error) {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return Caller{}, connect.NewError(connect.CodeUnauthenticated, "caller: no call information in the context")
	}
	return FromHeaders(info.RequestHeader())
}

// FromHeaders builds a Caller from the headers Traefik's ForwardAuth
// middleware sets (design doc 3章), never from a request field. It fails
// closed with CodeUnauthenticated on a missing or unrecognized principal
// header: ForwardAuth always sets valid ones, so anything else means
// something is wrong upstream.
//
// The status headers are honored only for the matching principal type, and
// only with the exact value "true". Traefik strips client-supplied copies of
// every one of these headers (deploy/helm/traefik/dynamic/middlewares.yml).
func FromHeaders(h Headers) (Caller, error) {
	id := h.Get(forwardauth.HeaderPrincipalID)
	if id == "" {
		return Caller{}, connect.NewError(connect.CodeUnauthenticated, "caller: missing "+forwardauth.HeaderPrincipalID+" header")
	}

	c := Caller{
		Principal: rbac.Principal{ID: id},
		ClientID:  h.Get(forwardauth.HeaderPrincipalClientID),
	}
	switch h.Get(forwardauth.HeaderPrincipalType) {
	case "user":
		c.Principal.Type = rbac.PrincipalUser
		c.IsOperator = h.Get(forwardauth.HeaderPrincipalOperator) == headerTrue
	case "service_account":
		c.Principal.Type = rbac.PrincipalServiceAccount
		c.IsTrustedSystemService = h.Get(forwardauth.HeaderPrincipalTrustedSystemService) == headerTrue
		if c.IsTrustedSystemService {
			c.ServiceName = h.Get(forwardauth.HeaderPrincipalServiceName)
			c.ServiceGroup = h.Get(forwardauth.HeaderPrincipalServiceGroup)
		}
	default:
		return Caller{}, connect.NewError(connect.CodeUnauthenticated, "caller: missing or unrecognized "+forwardauth.HeaderPrincipalType+" header")
	}
	return c, nil
}

// IdentityVerifier is the subset of *tokenverify.Verifier FromToken needs.
type IdentityVerifier interface {
	VerifyIdentity(tokenString string) (tokenverify.Identity, error)
}

// FromToken builds a Caller by verifying token directly. It is for services
// Traefik's ForwardAuth does not front (ADR-0049 Decision 3), which must
// verify the bearer token themselves. A token that fails verification is
// CodeUnauthenticated.
func FromToken(v IdentityVerifier, token string) (Caller, error) {
	identity, err := v.VerifyIdentity(token)
	if err != nil {
		return Caller{}, connecterr.Cause(connect.CodeUnauthenticated, fmt.Errorf("caller: verify token: %w", err))
	}
	return callerFromIdentity(identity), nil
}

func callerFromIdentity(identity tokenverify.Identity) Caller {
	return Caller{
		Principal:              identity.Principal,
		IsOperator:             identity.IsOperator,
		IsTrustedSystemService: identity.TrustedSystemService,
		ServiceName:            identity.ServiceName,
		ServiceGroup:           identity.ServiceGroup,
		ClientID:               identity.ClientID,
	}
}

// PrincipalIDFromContext resolves the caller principal id of ctx's RPC from
// Traefik's ForwardAuth headers (design doc 3章) - never from a request field,
// so a caller can't act on behalf of a different principal.
func PrincipalIDFromContext(ctx context.Context) (string, error) {
	c, err := FromContext(ctx)
	if err != nil {
		return "", err
	}
	return c.Principal.ID, nil
}

// RequireOperatorFromContext identifies ctx's caller from Traefik's
// ForwardAuth headers and admits Platform Operators only (ADR-0023:
// Operator-only RPCs are never guarded by CheckPermission).
func RequireOperatorFromContext(ctx context.Context) error {
	c, err := FromContext(ctx)
	if err != nil {
		return err
	}
	return c.RequireOperator()
}

// RequireOperatorOrTrustedSystemServiceFromContext identifies ctx's caller from
// Traefik's ForwardAuth headers and admits a Platform Operator or a trusted
// system service. It guards the Operator RPCs that platform automation (a
// service account driving the SDK) may also call; the identity-and-trust RPCs
// stay behind RequireOperatorFromContext.
func RequireOperatorOrTrustedSystemServiceFromContext(ctx context.Context) error {
	c, err := FromContext(ctx)
	if err != nil {
		return err
	}
	return c.RequireOperatorOrTrustedSystemService()
}

// RequireOperator denies unless the caller is a Platform Operator
// (ADR-0023: Operator-only RPCs are never guarded by CheckPermission).
func (c Caller) RequireOperator() error {
	if c.IsOperator && c.Principal.Type == rbac.PrincipalUser {
		return nil
	}
	return connect.Errorf(connect.CodePermissionDenied, "caller: principal %s is not a platform operator", c.Principal.ID)
}

// RequireTrustedSystemService denies unless the caller is a service account
// registered as a trusted system service (ADR-0025 Decision 3). A user is
// always rejected.
func (c Caller) RequireTrustedSystemService() error {
	if c.Principal.Type != rbac.PrincipalServiceAccount {
		return connect.Errorf(connect.CodePermissionDenied, "caller: principal %s is not a service account", c.Principal.ID)
	}
	if !c.IsTrustedSystemService {
		return connect.Errorf(connect.CodePermissionDenied, "caller: service account %s is not a trusted system service", c.Principal.ID)
	}
	return nil
}

// RequireOperatorOrTrustedSystemService denies unless the caller is a
// Platform Operator or a trusted system service (ADR-0029).
func (c Caller) RequireOperatorOrTrustedSystemService() error {
	if c.RequireOperator() == nil || c.RequireTrustedSystemService() == nil {
		return nil
	}
	return connect.Errorf(connect.CodePermissionDenied, "caller: principal %s is neither a platform operator nor a trusted system service", c.Principal.ID)
}
