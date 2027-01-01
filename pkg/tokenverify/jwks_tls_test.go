package tokenverify_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/pkg/platformtls"
	"github.com/lon9/minerva/pkg/platformtls/platformtlstest"
	"github.com/lon9/minerva/pkg/tokenverify"
)

// workload-auth reads Hydra's keys through the Platform's workload entryPoint.
func TestNewJWKSVerifier_withATrustingClientReadsKeysBehindAPrivateCA(t *testing.T) {
	// Arrange
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv, caFile := platformtlstest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": "k1", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": "https://hydra.example", "aud": "minerva-gateway", "sub": "app", "ext": map[string]any{"principal_type": "service_account", "principal_id": "00000000-0000-0000-0000-000000000001"}, "exp": time.Now().Add(time.Hour).Unix(),
	})
	token.Header["kid"] = "k1"
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	trust, err := platformtls.Load(caFile)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	// Act
	verifier, err := tokenverify.NewJWKSVerifier(ctx, srv.URL, "https://hydra.example", "minerva-gateway",
		tokenverify.WithHTTPClient(trust.HTTPClient(5*time.Second)))
	if err != nil {
		t.Fatalf("NewJWKSVerifier: %v", err)
	}
	_, err = verifier.Verify(signed)

	// Assert
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
}
