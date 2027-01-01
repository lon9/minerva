package main

import (
	"crypto/rsa"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/services/mcp-adapter/protomcp"
)

func signScopedToken(t *testing.T, key *rsa.PrivateKey, audience string, scopes []string, isOperator bool) string {
	t.Helper()
	signed, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": testIssuer,
		"aud": audience,
		"scp": scopes,
		"exp": time.Now().Add(10 * time.Minute).Unix(),
		"ext": map[string]any{"principal_type": "user", "principal_id": "user-1", "is_operator": isOperator},
	}).SignedString(key)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signed
}

func TestNewMux_acceptsOnlyMCPTokensWithAReadScope(t *testing.T) {
	key := mustGenerateRSAKey(t)
	cfg := testConfig()
	cases := []struct {
		name     string
		audience protomcp.Audience
		token    string
		want     int // 401, 403, or 0 = past authentication
	}{
		{"a gateway token is refused", protomcp.AudienceTenant, signScopedToken(t, key, "minerva-gateway", []string{"mcp:read"}, false), 401},
		{"a token with no scope is refused", protomcp.AudienceTenant, signScopedToken(t, key, "minerva-mcp", nil, false), 403},
		{"a read token is accepted", protomcp.AudienceTenant, signScopedToken(t, key, "minerva-mcp", []string{"mcp:read"}, false), 0},
		{"a scope named operator grants nothing", protomcp.AudienceOperator, signScopedToken(t, key, "minerva-mcp", []string{"mcp:read", "operator"}, false), 403},
		{"an operator's read token is accepted", protomcp.AudienceOperator, signScopedToken(t, key, "minerva-mcp", []string{"mcp:read"}, true), 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := mustMux(t, cfg, testVerifier(t, &key.PublicKey), cfg.SelfURL, tc.audience)
			req := httptest.NewRequest("POST", "/", nil)
			req.Header.Set("Authorization", "Bearer "+tc.token)
			rec := httptest.NewRecorder()

			mux.ServeHTTP(rec, req)

			refused := rec.Code == 401 || rec.Code == 403
			if (tc.want == 0 && refused) || (tc.want != 0 && rec.Code != tc.want) {
				t.Errorf("status = %d, want %d", rec.Code, tc.want)
			}
		})
	}
}

func TestNewMux_advertisesTheMCPScopes(t *testing.T) {
	key := mustGenerateRSAKey(t)
	cfg := testConfig()
	mux := mustMux(t, cfg, testVerifier(t, &key.PublicKey), cfg.SelfURL, protomcp.AudienceTenant)
	rec := httptest.NewRecorder()

	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/.well-known/oauth-protected-resource", nil))

	var body struct {
		Scopes []string `json:"scopes_supported"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal PRM body: %v", err)
	}
	if want := []string{"mcp:read", "mcp:write", "offline_access"}; !slices.Equal(body.Scopes, want) {
		t.Errorf("scopes_supported = %v, want %v", body.Scopes, want)
	}
}

// An MCP client asks for the scopes the 401 challenge names, if it names any,
// instead of scopes_supported. A challenge naming mcp:read would keep every
// client from ever asking to write, and "operator" is not an OAuth2 scope.
func TestNewMux_challengeNamesNoScope(t *testing.T) {
	key := mustGenerateRSAKey(t)
	cfg := testConfig()
	for _, audience := range []protomcp.Audience{protomcp.AudienceTenant, protomcp.AudienceOperator} {
		mux := mustMux(t, cfg, testVerifier(t, &key.PublicKey), cfg.SelfURL, audience)
		rec := httptest.NewRecorder()

		mux.ServeHTTP(rec, httptest.NewRequest("POST", "/", nil))

		challenge := rec.Header().Get("WWW-Authenticate")
		if rec.Code != 401 || !strings.Contains(challenge, "resource_metadata=") || strings.Contains(challenge, "scope=") {
			t.Errorf("status = %d, challenge = %q, want a 401 pointing at the metadata and naming no scope", rec.Code, challenge)
		}
	}
}
