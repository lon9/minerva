package main

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/pkg/tokenverify"
	"github.com/lon9/minerva/services/mcp-adapter/protomcp"
)

const (
	testIssuer   = "https://hydra.minerva.internal/"
	testAudience = "minerva-mcp"
)

func mustGenerateRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	return key
}

func testVerifier(t *testing.T, pub *rsa.PublicKey) *tokenverify.Verifier {
	t.Helper()
	return tokenverify.NewVerifier(tokenverify.Config{
		Keyfunc: func(*jwt.Token) (any, error) {
			return pub, nil
		},
		Issuer:            testIssuer,
		Audience:          testAudience,
		AllowedAlgorithms: []string{"RS256"},
	})
}

func signTestToken(t *testing.T, key *rsa.PrivateKey, principalID string) string {
	t.Helper()
	claims := jwt.MapClaims{
		"iss": testIssuer,
		"aud": testAudience,
		"scp": []string{"mcp:read"},
		"exp": time.Now().Add(10 * time.Minute).Unix(),
		"ext": map[string]any{
			"principal_type": "user",
			"principal_id":   principalID,
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signed
}

func TestTokenVerifierAdapter_validTokenReturnsTokenInfoWithUserIDAndRawToken(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	adapter := tokenVerifierAdapter(testVerifier(t, &key.PublicKey))
	token := signTestToken(t, key, "user-123")

	// Act
	info, err := adapter(t.Context(), token, nil)

	// Assert
	if err != nil {
		t.Fatalf("adapter: %v", err)
	}
	if info.UserID != "user-123" {
		t.Errorf("UserID = %q, want %q", info.UserID, "user-123")
	}
	if got, _ := info.Extra[tokenExtraKey].(string); got != token {
		t.Errorf("Extra[%q] = %q, want the original token string", tokenExtraKey, got)
	}
}

func TestTokenVerifierAdapter_invalidTokenReturnsErrInvalidToken(t *testing.T) {
	// Arrange: ADR-0034's WWW-Authenticate/401 behavior depends on this
	// error unwrapping to auth.ErrInvalidToken (go-sdk/auth.verify checks
	// errors.Is(err, ErrInvalidToken) to decide the response is 401, not
	// 500).
	key := mustGenerateRSAKey(t)
	adapter := tokenVerifierAdapter(testVerifier(t, &key.PublicKey))

	// Act
	_, err := adapter(t.Context(), "not-a-jwt", nil)

	// Assert
	if err == nil {
		t.Fatal("expected an error for a malformed token")
	}
}

func testConfig() config {
	return config{
		SelfURL:               "https://mcp.minerva.example/",
		ControlPlaneEndpoint:  "gateway.minerva.example:443",
		JWKSURL:               "http://hydra:4444/.well-known/jwks.json",
		JWTIssuer:             testIssuer,
		OperatorSelfURL:       "https://mcp-operator.minerva.internal/",
		PlatformAdminEndpoint: "platform-admin.minerva.internal:443",
	}
}

func TestNewMux_servesProtectedResourceMetadata(t *testing.T) {
	// Arrange: ADR-0034 Decision 2 - RFC 9728 PRM must point clients at
	// this MCP Adapter as the resource and at Hydra as the authorization
	// server, unauthenticated.
	key := mustGenerateRSAKey(t)
	cfg := testConfig()
	mux := mustMux(t, cfg, testVerifier(t, &key.PublicKey), cfg.SelfURL, protomcp.AudienceTenant)

	req := httptest.NewRequest("GET", "/.well-known/oauth-protected-resource", nil)
	rec := httptest.NewRecorder()

	// Act
	mux.ServeHTTP(rec, req)

	// Assert
	if rec.Code != 200 {
		t.Fatalf("status = %d, want 200, body: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal PRM body: %v", err)
	}
	if body.Resource != "https://mcp.minerva.example/" {
		t.Errorf("resource = %q, want %q", body.Resource, "https://mcp.minerva.example/")
	}
	if len(body.AuthorizationServers) != 1 || body.AuthorizationServers[0] != testIssuer {
		t.Errorf("authorization_servers = %v, want [%q]", body.AuthorizationServers, testIssuer)
	}
}

// TestNewMux_operatorListenerServesItsOwnProtectedResourceMetadata guards
// ADR-0036: the Operator listener is built from the same newMux, but with
// its own OperatorSelfURL as the RFC 9728 resource (it is a distinct OAuth
// 2.1 resource reachable through a distinct network boundary, not merely a
// second copy of the Tenant listener).
func TestNewMux_operatorListenerServesItsOwnProtectedResourceMetadata(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	cfg := testConfig()
	mux := mustMux(t, cfg, testVerifier(t, &key.PublicKey), cfg.OperatorSelfURL, protomcp.AudienceOperator)

	req := httptest.NewRequest("GET", "/.well-known/oauth-protected-resource", nil)
	rec := httptest.NewRecorder()

	// Act
	mux.ServeHTTP(rec, req)

	// Assert
	if rec.Code != 200 {
		t.Fatalf("status = %d, want 200, body: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Resource string `json:"resource"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal PRM body: %v", err)
	}
	if body.Resource != cfg.OperatorSelfURL {
		t.Errorf("resource = %q, want %q", body.Resource, cfg.OperatorSelfURL)
	}
}

func TestNewMux_rejectsRequestsWithoutBearerTokenAndAdvertisesPRM(t *testing.T) {
	// Arrange: ADR-0034 Decision 2 - a request with no/invalid Bearer token
	// must get 401 with a WWW-Authenticate header pointing at the PRM URL,
	// so MCP-spec clients can auto-discover the authorization server.
	key := mustGenerateRSAKey(t)
	cfg := testConfig()
	mux := mustMux(t, cfg, testVerifier(t, &key.PublicKey), cfg.SelfURL, protomcp.AudienceTenant)

	req := httptest.NewRequest("POST", "/", nil)
	rec := httptest.NewRecorder()

	// Act
	mux.ServeHTTP(rec, req)

	// Assert
	if rec.Code != 401 {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	wwwAuth := rec.Header().Get("WWW-Authenticate")
	if !strings.Contains(wwwAuth, "resource_metadata=") {
		t.Errorf("WWW-Authenticate = %q, want it to carry resource_metadata=", wwwAuth)
	}
	if !strings.Contains(wwwAuth, "oauth-protected-resource") {
		t.Errorf("WWW-Authenticate = %q, want it to point at the PRM path", wwwAuth)
	}
}

func signOperatorTestToken(t *testing.T, key *rsa.PrivateKey, principalID string, isOperator bool) string {
	t.Helper()
	claims := jwt.MapClaims{
		"iss": testIssuer,
		"aud": testAudience,
		"scp": []string{"mcp:read"},
		"exp": time.Now().Add(10 * time.Minute).Unix(),
		"ext": map[string]any{
			"principal_type": "user",
			"principal_id":   principalID,
			"is_operator":    isOperator,
		},
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(key)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signed
}

// TestNewMux_operatorListenerRequiresTheOperatorClaim guards TST-16 G-35: a
// tenant user's token (valid issuer and audience, no is_operator claim) must be
// refused by the Operator listener itself, not only by the backend.
func TestNewMux_operatorListenerRequiresTheOperatorClaim(t *testing.T) {
	key := mustGenerateRSAKey(t)
	cfg := testConfig()
	cases := []struct {
		name       string
		audience   protomcp.Audience
		selfURL    string
		isOperator bool
		wantForbid bool
	}{
		{"operator listener, tenant token", protomcp.AudienceOperator, cfg.OperatorSelfURL, false, true},
		{"operator listener, operator token", protomcp.AudienceOperator, cfg.OperatorSelfURL, true, false},
		{"tenant listener, tenant token", protomcp.AudienceTenant, cfg.SelfURL, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := mustMux(t, cfg, testVerifier(t, &key.PublicKey), tc.selfURL, tc.audience)
			req := httptest.NewRequest("POST", "/", nil)
			req.Header.Set("Authorization", "Bearer "+signOperatorTestToken(t, key, "user-1", tc.isOperator))
			rec := httptest.NewRecorder()

			mux.ServeHTTP(rec, req)

			if got := rec.Code == 403; got != tc.wantForbid {
				t.Errorf("status = %d, forbidden = %v, want %v", rec.Code, got, tc.wantForbid)
			}
		})
	}
}

// mustMux is newMux with its connections closed when the test ends.
func mustMux(t *testing.T, cfg config, verifier *tokenverify.Verifier, selfURL string, audience protomcp.Audience) *http.ServeMux {
	t.Helper()
	mux, conns, err := newMux(cfg, verifier, selfURL, audience)
	if err != nil {
		t.Fatalf("newMux: %v", err)
	}
	t.Cleanup(func() { _ = conns.Close() })
	return mux
}
