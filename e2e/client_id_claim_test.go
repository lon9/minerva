package e2e

import (
	"testing"

	"github.com/golang-jwt/jwt/v5"
)

// accessTokenClaim returns one top-level claim of the token without verifying
// its signature: only what Hydra put in the token matters here.
func accessTokenClaim(t *testing.T, token, name string) any {
	t.Helper()
	claims := jwt.MapClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(token, claims); err != nil {
		t.Fatalf("parse access token: %v", err)
	}
	return claims[name]
}

// TestAccessTokenClientID_HydraPutsTheClientIDInEveryAccessToken is the check
// audit-log-design.md 7章 asks for before recording the token's client_id: a
// real Hydra's JWT access token carries the top-level client_id claim, for a
// user's authorization code flow and for a service account's client
// credentials grant alike. Dynamic Client Registration is disabled in
// Hydra (docs/design/mcp-adapter-design.md, ADR-0165), so today those are the
// only two kinds of client.
func TestAccessTokenClientID_HydraPutsTheClientIDInEveryAccessToken(t *testing.T) {
	h := startPlatformStatusHarness(t)

	t.Run("user token from the authorization code flow", func(t *testing.T) {
		// Arrange / Act
		tokens := driveLoginFlowTokens(t, h.hydra, h.iamAdminBaseURL, "openid")

		// Assert
		if got := accessTokenClaim(t, tokens.AccessToken, "client_id"); got != e2eHydraClientID {
			t.Errorf("client_id = %v, want %q", got, e2eHydraClientID)
		}
	})

	t.Run("service account token from the client credentials grant", func(t *testing.T) {
		// Arrange
		_, clientID, clientSecret := h.createServiceAccount(t, "client-id-claim")

		// Act
		token := h.serviceAccountToken(t, clientID, clientSecret)

		// Assert
		if got := accessTokenClaim(t, token, "client_id"); got != clientID {
			t.Errorf("client_id = %v, want %q", got, clientID)
		}
	})
}
