package tokenverify

import (
	"context"
	"fmt"
	"net/http"

	"github.com/MicahParks/keyfunc/v3"
)

// allowedSigningAlgorithms is the fixed alg allowlist (design doc 3) used by
// every Verifier built via NewJWKSVerifier. RS256 is Hydra's default access
// token signing algorithm (design doc 3 - Hydra's `jwt` access token
// strategy). Kept unexported: callers that need a different allowlist (e.g.
// tests) use NewVerifier directly.
var allowedSigningAlgorithms = []string{"RS256"}

// JWKSOption adjusts how NewJWKSVerifier fetches the keys.
type JWKSOption func(*keyfunc.Override)

// WithHTTPClient fetches the keys with client, e.g. one that trusts a private CA.
func WithHTTPClient(client *http.Client) JWKSOption {
	return func(o *keyfunc.Override) { o.Client = client }
}

// NewJWKSVerifier builds a Verifier that fetches and caches its signing keys
// from jwksURL (Hydra's JWKS endpoint; design doc 3). The returned Verifier
// keeps its key set refreshed for the lifetime of ctx.
func NewJWKSVerifier(ctx context.Context, jwksURL, issuer, audience string, opts ...JWKSOption) (*Verifier, error) {
	var override keyfunc.Override
	for _, opt := range opts {
		opt(&override)
	}
	kf, err := keyfunc.NewDefaultOverrideCtx(ctx, []string{jwksURL}, override)
	if err != nil {
		return nil, fmt.Errorf("tokenverify: fetch jwks from %s: %w", jwksURL, err)
	}

	return NewVerifier(Config{
		Keyfunc:           kf.Keyfunc,
		Issuer:            issuer,
		Audience:          audience,
		AllowedAlgorithms: allowedSigningAlgorithms,
	}), nil
}
