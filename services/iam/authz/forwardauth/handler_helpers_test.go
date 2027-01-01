package forwardauth_test

import (
	"crypto/rand"
	"crypto/rsa"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// Test helpers shared by handler_test.go. The equivalent Verifier-level
// helpers used to also cover verifier_test.go/jwks_test.go directly, but
// those tests moved to pkg/tokenverify when Verifier was promoted there
// (ADR-0034 Decision 2); this file keeps only what Handler's own tests need.

const (
	testIssuer   = "https://hydra.minerva.internal/"
	testAudience = "minerva-gateway"
)

func mustGenerateRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	return key
}

// signedToken builds a JWT signed with signingMethod/key, applying mutate to
// the claims before signing so each test can produce a specific malformed or
// valid token without duplicating the boilerplate.
func signedToken(t *testing.T, signingMethod jwt.SigningMethod, key any, mutate func(*jwt.MapClaims)) string {
	t.Helper()
	claims := jwt.MapClaims{
		"iss": testIssuer,
		"aud": testAudience,
		"exp": time.Now().Add(10 * time.Minute).Unix(),
		"iat": time.Now().Unix(),
		// Nested under "ext", matching real Hydra's JWT access token
		// strategy (pkg/tokenverify's tests document the confirmation
		// against a real oryd/hydra container).
		"ext": map[string]any{
			"principal_type": "user",
			"principal_id":   "user-123",
		},
	}
	if mutate != nil {
		mutate(&claims)
	}
	token := jwt.NewWithClaims(signingMethod, claims)
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signed
}

// extClaims returns the mutable "ext" map from claims built by signedToken,
// for tests that need to tweak principal_type/principal_id specifically.
func extClaims(c *jwt.MapClaims) map[string]any {
	return (*c)["ext"].(map[string]any)
}

func newTestVerifier(pub *rsa.PublicKey) *forwardauth.Verifier {
	return forwardauth.NewVerifier(forwardauth.Config{
		Keyfunc: func(*jwt.Token) (any, error) {
			return pub, nil
		},
		Issuer:            testIssuer,
		Audience:          testAudience,
		AllowedAlgorithms: []string{"RS256"},
	})
}
