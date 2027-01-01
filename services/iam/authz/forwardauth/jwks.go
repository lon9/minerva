package forwardauth

import (
	"context"

	"github.com/lon9/minerva/pkg/tokenverify"
)

// NewJWKSVerifier builds a Verifier that fetches and caches its signing keys
// from jwksURL (Hydra's JWKS endpoint; design doc 3). See
// tokenverify.NewJWKSVerifier.
func NewJWKSVerifier(ctx context.Context, jwksURL, issuer, audience string) (*Verifier, error) {
	return tokenverify.NewJWKSVerifier(ctx, jwksURL, issuer, audience)
}
