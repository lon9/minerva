// Package tokenverify verifies IAM access tokens (JWT bearer tokens issued by
// Hydra): signature (via a JWKS-backed keyfunc), iss/aud/exp claims, and a
// fixed alg allowlist, then reports the token's principal_type/principal_id.
//
// This is AuthN (identity), not AuthZ (permissions) - it answers "who is
// this" from the token alone. It is shared by every service that needs to
// verify a bearer token itself: services/iam/authz/forwardauth (Traefik's
// ForwardAuth endpoint) and cmd/mcp-adapter (the MCP Adapter's OAuth 2.1
// Resource Server, ADR-0034 Decision 2) both build a Verifier from this
// package rather than duplicating the JWT verification logic.
package tokenverify

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/pkg/mcpaccess"
	"github.com/lon9/minerva/pkg/rbac"
)

// principalClaims are the only custom claims IAM's access tokens carry:
// principal_type/principal_id (design doc 3), plus the platform-level status
// claims of ADR-0049 (is_operator, trusted_system_service, service_name).
// permission_key and other resolved tenant-authorization data are
// deliberately never placed in the token.
//
// They arrive nested under "ext", not as top-level claims: Ory Hydra's JWT
// access token strategy nests whatever hydralogin.TokenHookHandler returns
// under "session.access_token" into the issued token's "ext" claim
// (confirmed by running a real oryd/hydra container through the full
// login->consent->token flow).
type principalClaims struct {
	jwt.RegisteredClaims
	// ClientID is Hydra's own top-level client_id claim: the OAuth2 client the
	// token was issued to. It is not part of ext, which is what the token hook
	// controls; a client_id inside ext is ignored. Decoded as any for the same
	// reason as the status claims below.
	ClientID any `json:"client_id"`
	// Scp and Scope are the two spellings of the granted OAuth2 scopes: Hydra
	// writes the list "scp" by default.
	Scp   any `json:"scp"`
	Scope any `json:"scope"`
	Ext   struct {
		PrincipalType string `json:"principal_type"`
		PrincipalID   string `json:"principal_id"`
		// The status claims are decoded as any and type-asserted, so a
		// wrongly typed value reads as false/empty instead of failing the
		// whole token's decode (see boolClaim/stringClaim).
		IsOperator           any `json:"is_operator"`
		TrustedSystemService any `json:"trusted_system_service"`
		ServiceName          any `json:"service_name"`
		ServiceGroup         any `json:"service_group"`
	} `json:"ext"`
}

// Identity is what a verified access token says about its bearer: the
// principal, plus its platform-level status (ADR-0049). The status fields
// are false/empty unless the token carries the matching, correctly typed
// claim.
type Identity struct {
	Principal rbac.Principal
	// IsOperator is true only for a user principal the token hook found in
	// platform_operators.
	IsOperator bool
	// TrustedSystemService is true only for a service account principal the
	// token hook found in trusted_system_services.
	TrustedSystemService bool
	// ServiceName is the trusted service's registered name. It is empty
	// unless TrustedSystemService is true: a tenant can name its own service
	// account anything, so the name alone is never evidence of anything.
	ServiceName string
	// ServiceGroup is the service the trusted service account belongs to
	// (ADR-0098). Like ServiceName it is empty unless TrustedSystemService
	// is true.
	ServiceGroup string
	// ClientID is the OAuth2 client the token was issued to, as Hydra signed
	// it into the token, or "" if the token has none. It says which
	// application acted for the principal (the Web Console, the CLI, the MCP
	// Adapter's client), not who the principal is.
	ClientID string
	// MCP is true for a token issued to an MCP client (its audience includes
	// mcpaccess.Audience). Whoever accepts such a token must limit it with
	// mcpaccess.Allows. Only a verifier that opted in with AcceptingMCP
	// returns it.
	MCP bool
	// Scopes are the OAuth2 scopes granted to the token.
	Scopes []string
}

// Config configures a Verifier.
type Config struct {
	// Keyfunc resolves the key used to verify a token's signature (design
	// doc 3: JWKS-based). See NewJWKSVerifier for the production wiring
	// that fetches this from Hydra's JWKS endpoint.
	Keyfunc jwt.Keyfunc
	// Issuer is the required `iss` claim value.
	Issuer string
	// Audience is the required `aud` claim value.
	Audience string
	// AllowedAlgorithms fixes the acceptable `alg` values (design doc 3:
	// "algは許可リストで固定し、alg: noneやアルゴリズム混同を防ぐ"). Any
	// token signed with an algorithm outside this list is rejected before
	// Keyfunc is even consulted.
	AllowedAlgorithms []string
}

// Verifier verifies IAM access tokens and extracts their principal.
type Verifier struct {
	keyfunc           jwt.Keyfunc
	issuer            string
	audience          string
	acceptMCP         bool
	allowedAlgorithms []string
}

// NewVerifier builds a Verifier from cfg.
func NewVerifier(cfg Config) *Verifier {
	return &Verifier{
		keyfunc:           cfg.Keyfunc,
		issuer:            cfg.Issuer,
		audience:          cfg.Audience,
		allowedAlgorithms: cfg.AllowedAlgorithms,
	}
}

// AcceptingMCP returns a copy of v that also accepts MCP clients' tokens, marked
// Identity.MCP. Only a caller that enforces mcpaccess.Allows may use it.
func (v *Verifier) AcceptingMCP() *Verifier {
	accepting := *v
	accepting.acceptMCP = true
	return &accepting
}

// Verify checks tokenString's signature, iss, aud, and exp, then returns the
// principal it identifies. Any failure - malformed token, bad signature,
// disallowed alg, wrong iss/aud, expired or missing exp, or an
// unrecognized/missing principal claim - is returned as an error; callers
// must treat that as an authentication failure (401), never as an implicit
// identity. Callers that also need the platform status claims use
// VerifyIdentity.
func (v *Verifier) Verify(tokenString string) (rbac.Principal, error) {
	identity, err := v.VerifyIdentity(tokenString)
	if err != nil {
		return rbac.Principal{}, err
	}
	return identity.Principal, nil
}

// VerifyIdentity is Verify plus the platform status claims (ADR-0049). It
// fails in exactly the same cases as Verify; a malformed status claim is not
// a failure, it just reads as false/empty.
func (v *Verifier) VerifyIdentity(tokenString string) (Identity, error) {
	opts := []jwt.ParserOption{
		jwt.WithValidMethods(v.allowedAlgorithms),
		jwt.WithIssuer(v.issuer),
		jwt.WithExpirationRequired(),
	}
	// jwt.WithAudience is variadic (golang-jwt/jwt/v5 v5.3+): calling it
	// with v.audience unconditionally would pass a one-element []string{""}
	// when v.audience is empty, which the library treats as "an audience
	// IS required" rather than Config.Audience's documented "empty string
	// disables the check" - only add the option when there's a real value
	// to check.
	switch {
	case v.audience != "" && v.acceptMCP:
		// Either one: WithAudience requires any of its arguments.
		opts = append(opts, jwt.WithAudience(v.audience, mcpaccess.Audience))
	case v.audience != "":
		opts = append(opts, jwt.WithAudience(v.audience))
	}

	claims := &principalClaims{}
	_, err := jwt.ParseWithClaims(tokenString, claims, v.keyfunc, opts...)
	if err != nil {
		return Identity{}, fmt.Errorf("tokenverify: verify token: %w", err)
	}

	principalType, err := parsePrincipalType(claims.Ext.PrincipalType)
	if err != nil {
		return Identity{}, err
	}
	if claims.Ext.PrincipalID == "" {
		return Identity{}, errors.New("tokenverify: token missing principal_id claim")
	}

	// An MCP token carries scopes this verifier would ignore, so one that did not
	// opt in refuses it even when its own audience is listed too.
	isMCP := slices.Contains(claims.Audience, mcpaccess.Audience)
	if isMCP && !v.acceptMCP && v.audience != mcpaccess.Audience {
		return Identity{}, errors.New("tokenverify: MCP client token is not accepted here")
	}

	identity := Identity{
		Principal: rbac.Principal{Type: principalType, ID: claims.Ext.PrincipalID},
		ClientID:  stringClaim(claims.ClientID),
		MCP:       isMCP,
		Scopes:    scopeClaim(claims.Scp, claims.Scope),
	}
	switch principalType {
	case rbac.PrincipalUser:
		identity.IsOperator = boolClaim(claims.Ext.IsOperator)
	case rbac.PrincipalServiceAccount:
		identity.TrustedSystemService = boolClaim(claims.Ext.TrustedSystemService)
		if identity.TrustedSystemService {
			identity.ServiceName = stringClaim(claims.Ext.ServiceName)
			identity.ServiceGroup = stringClaim(claims.Ext.ServiceGroup)
		}
	}
	return identity, nil
}

// boolClaim is true only for a JSON true; anything else (absent, null, a
// string, a number) is false.
func boolClaim(v any) bool {
	b, ok := v.(bool)
	return ok && b
}

// stringClaim returns v if it is a JSON string, and "" otherwise.
func stringClaim(v any) string {
	s, _ := v.(string)
	return s
}

// scopeClaim reads the granted scopes from the "scp" list or the space-separated
// "scope" string. Any other shape is no scope.
func scopeClaim(scp, scope any) []string {
	if list, ok := scp.([]any); ok {
		var out []string
		for _, item := range list {
			if s := stringClaim(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return strings.Fields(stringClaim(scope))
}

// parsePrincipalType maps the token's principal_type claim to
// rbac.PrincipalType. Only "user" and "service_account" are accepted -
// design doc 5: Group is never the subject of a token, only a RoleBinding
// target, so a token claiming principal_type=group (or anything else
// unrecognized) is rejected rather than silently mapped to a zero value.
func parsePrincipalType(s string) (rbac.PrincipalType, error) {
	switch s {
	case "user":
		return rbac.PrincipalUser, nil
	case "service_account":
		return rbac.PrincipalServiceAccount, nil
	default:
		return 0, fmt.Errorf("tokenverify: invalid principal_type claim %q", s)
	}
}
