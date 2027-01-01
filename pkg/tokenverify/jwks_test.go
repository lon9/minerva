package tokenverify_test

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/pkg/tokenverify"
)

const testKeyID = "test-key-1"

type rsaKeyPair struct {
	Private *rsa.PrivateKey
	Public  *rsa.PublicKey
}

func mustGenerateRSAKeyPair(t *testing.T) *rsaKeyPair {
	t.Helper()
	key := mustGenerateRSAKey(t)
	return &rsaKeyPair{Private: key, Public: &key.PublicKey}
}

func b64url(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

// newJWKSTestServer serves a JWKS document (design doc 3) exposing key's
// public component under testKeyID, matching the shape Hydra's JWKS
// endpoint publishes.
func newJWKSTestServer(t *testing.T, key *rsaKeyPair) *httptest.Server {
	t.Helper()

	eBytes := make([]byte, 8)
	binary.BigEndian.PutUint64(eBytes, uint64(key.Public.E))
	// Trim leading zero bytes so the encoded exponent matches the compact
	// form real JWKS documents use (e.g. "AQAB" for 65537).
	for len(eBytes) > 1 && eBytes[0] == 0 {
		eBytes = eBytes[1:]
	}

	jwk := map[string]any{
		"kty": "RSA",
		"use": "sig",
		"alg": "RS256",
		"kid": testKeyID,
		"n":   b64url(key.Public.N.Bytes()),
		"e":   b64url(eBytes),
	}
	body, err := json.Marshal(map[string]any{"keys": []any{jwk}})
	if err != nil {
		t.Fatalf("marshal jwks: %v", err)
	}

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
}

func TestNewJWKSVerifier_verifiesTokenSignedByFetchedKey(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKeyPair(t)
	server := newJWKSTestServer(t, key)
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	v, err := tokenverify.NewJWKSVerifier(ctx, server.URL, testIssuer, testAudience)
	if err != nil {
		t.Fatalf("NewJWKSVerifier: %v", err)
	}

	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": testIssuer,
		"aud": testAudience,
		"exp": time.Now().Add(10 * time.Minute).Unix(),
		// Nested under "ext", matching real Hydra's JWT access token
		// strategy (see verifier_test.go's TestVerifier_Verify_acceptsRealHydraExtClaimShape).
		"ext": map[string]any{
			"principal_type": "user",
			"principal_id":   "user-123",
		},
	})
	token.Header["kid"] = testKeyID
	signed, err := token.SignedString(key.Private)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	// Act
	principal, err := v.Verify(signed)

	// Assert
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if principal.ID != "user-123" {
		t.Fatalf("principal.ID = %q, want %q", principal.ID, "user-123")
	}
}

func TestNewJWKSVerifier_rejectsTokenFromUnknownKeyID(t *testing.T) {
	// Arrange: the JWKS endpoint only publishes `key`, but the token is
	// signed by a different key with a kid the server never advertised.
	key := mustGenerateRSAKeyPair(t)
	attackerKey := mustGenerateRSAKeyPair(t)
	server := newJWKSTestServer(t, key)
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	v, err := tokenverify.NewJWKSVerifier(ctx, server.URL, testIssuer, testAudience)
	if err != nil {
		t.Fatalf("NewJWKSVerifier: %v", err)
	}

	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": testIssuer,
		"aud": testAudience,
		"exp": time.Now().Add(10 * time.Minute).Unix(),
		// Nested under "ext", matching real Hydra's JWT access token
		// strategy (see verifier_test.go's TestVerifier_Verify_acceptsRealHydraExtClaimShape).
		"ext": map[string]any{
			"principal_type": "user",
			"principal_id":   "user-123",
		},
	})
	token.Header["kid"] = "unknown-key"
	signed, err := token.SignedString(attackerKey.Private)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	// Act
	_, verifyErr := v.Verify(signed)

	// Assert
	if verifyErr == nil {
		t.Fatal("expected token signed by an unpublished key to be rejected")
	}
}

func TestNewJWKSVerifier_verifyFailsClosedWhenJWKSEndpointUnreachable(t *testing.T) {
	// Arrange: point at an address that is guaranteed not to be listening.
	// The underlying JWKS client is deliberately resilient at construction
	// time - it does not fail synchronously on the first fetch, so that a
	// transient JWKS outage at startup doesn't prevent IAM Authz from coming
	// up at all; it logs and keeps retrying in the background instead. What
	// must still fail closed is Verify() itself: with no keys ever
	// successfully fetched, it cannot have anything to check a signature
	// against, so it must reject every token (design doc 6.6).
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	v, err := tokenverify.NewJWKSVerifier(ctx, "http://127.0.0.1:1/jwks.json", testIssuer, testAudience)
	if err != nil {
		t.Fatalf("NewJWKSVerifier: %v", err)
	}

	key := mustGenerateRSAKeyPair(t)
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": testIssuer,
		"aud": testAudience,
		"exp": time.Now().Add(10 * time.Minute).Unix(),
		// Nested under "ext", matching real Hydra's JWT access token
		// strategy (see verifier_test.go's TestVerifier_Verify_acceptsRealHydraExtClaimShape).
		"ext": map[string]any{
			"principal_type": "user",
			"principal_id":   "user-123",
		},
	})
	token.Header["kid"] = testKeyID
	signed, err := token.SignedString(key.Private)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	// Act
	_, verifyErr := v.Verify(signed)

	// Assert
	if verifyErr == nil {
		t.Fatal("expected Verify to fail closed when the JWKS was never successfully fetched")
	}
}
