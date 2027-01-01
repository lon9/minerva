// Package forwardauth implements IAM Authz's ForwardAuth HTTP verification
// endpoint (design doc 3 and 6.6): it verifies a bearer access token via
// pkg/tokenverify, then reports the token's principal_type/principal_id as
// response headers Traefik forwards downstream.
//
// The JWT verification logic itself lives in pkg/tokenverify (promoted from
// this package, ADR-0034 Decision 2, once cmd/mcp-adapter became a second
// consumer of the same Bearer-token verification). Verifier and Config are
// aliases so existing callers of this package are unaffected.
package forwardauth

import (
	"github.com/lon9/minerva/pkg/tokenverify"
)

// Config configures a Verifier. See tokenverify.Config.
type Config = tokenverify.Config

// Verifier verifies IAM access tokens and extracts their principal. See
// tokenverify.Verifier.
type Verifier = tokenverify.Verifier

// NewVerifier builds a Verifier from cfg.
func NewVerifier(cfg Config) *Verifier {
	return tokenverify.NewVerifier(cfg)
}
