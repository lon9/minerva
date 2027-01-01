package tokenverify_test

import (
	"slices"
	"testing"

	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/pkg/tokenverify"
)

func mcpToken(audience any, scopes any) func(*jwt.MapClaims) {
	return func(c *jwt.MapClaims) {
		(*c)["aud"] = audience
		if scopes != nil {
			(*c)["scp"] = scopes
		}
	}
}

func TestVerifier_MCPAudience(t *testing.T) {
	key := mustGenerateRSAKey(t)
	plain := newTestVerifier(&key.PublicKey)
	accepting := plain.AcceptingMCP()
	cases := []struct {
		name     string
		verifier *tokenverify.Verifier
		audience any
		wantErr  bool
		wantMCP  bool
	}{
		{"a verifier refuses MCP tokens unless it opts in", plain, "minerva-mcp", true, false},
		{"an opted-in verifier accepts an MCP token and marks it", accepting, []string{"minerva-mcp"}, false, true},
		{"an opted-in verifier still accepts its own audience", accepting, testAudience, false, false},
		{"a token for both audiences counts as MCP, the narrower one", accepting, []string{testAudience, "minerva-mcp"}, false, true},
		{"an opted-in verifier refuses any other audience", accepting, "somebody-else", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token := signedToken(t, jwt.SigningMethodRS256, key, mcpToken(tc.audience, nil))

			identity, err := tc.verifier.VerifyIdentity(token)

			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if identity.MCP != tc.wantMCP {
				t.Errorf("MCP = %v, want %v", identity.MCP, tc.wantMCP)
			}
		})
	}
}

// A token for both audiences must be restricted even by a verifier that did not
// opt in: it cannot enforce the MCP scopes, so it must refuse.
func TestVerifier_refusesBothAudiencesWithoutOptIn(t *testing.T) {
	key := mustGenerateRSAKey(t)
	token := signedToken(t, jwt.SigningMethodRS256, key, mcpToken([]string{testAudience, "minerva-mcp"}, nil))

	if _, err := newTestVerifier(&key.PublicKey).VerifyIdentity(token); err == nil {
		t.Fatal("err = nil, want the MCP token refused")
	}
}

func TestVerifier_reportsScopes(t *testing.T) {
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey).AcceptingMCP()
	cases := []struct {
		name  string
		claim string
		value any
		want  []string
	}{
		{"scp list, Hydra's default", "scp", []string{"mcp:read", "offline_access"}, []string{"mcp:read", "offline_access"}},
		{"space-separated scope", "scope", "mcp:read mcp:write", []string{"mcp:read", "mcp:write"}},
		{"a wrongly typed claim is no scope", "scp", 7, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
				(*c)["aud"] = "minerva-mcp"
				(*c)[tc.claim] = tc.value
			})

			identity, err := v.VerifyIdentity(token)

			if err != nil {
				t.Fatalf("VerifyIdentity: %v", err)
			}
			if !slices.Equal(identity.Scopes, tc.want) {
				t.Errorf("Scopes = %v, want %v", identity.Scopes, tc.want)
			}
		})
	}
}
