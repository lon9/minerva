package forwardauth_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

func TestHandler_ServeHTTP_limitsMCPTokensToTheirScope(t *testing.T) {
	const (
		read  = "/paas.project.v1.ProjectService/GetProject"
		write = "/paas.project.v1.ProjectService/CreateEnvironment"
	)
	cases := []struct {
		name   string
		scopes []string
		uri    string
		want   int
	}{
		{"read scope reads", []string{"mcp:read"}, read, http.StatusOK},
		{"a query string does not change the procedure", []string{"mcp:read"}, read + "?connect=v1", http.StatusOK},
		{"read scope cannot write", []string{"mcp:read"}, write, http.StatusForbidden},
		{"write scope writes", []string{"mcp:read", "mcp:write"}, write, http.StatusOK},
		{"an RPC that is not a tool is refused", []string{"mcp:write"}, "/paas.secret.v1.SecretService/AccessSecretVersion", http.StatusForbidden},
		{"a tenant application's path is refused", []string{"mcp:write"}, "/index.html", http.StatusForbidden},
		{"an unknown request is refused", []string{"mcp:write"}, "", http.StatusForbidden},
		{"no scope allows nothing", nil, read, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key := mustGenerateRSAKey(t)
			h := &forwardauth.Handler{Verifier: newTestVerifier(&key.PublicKey).AcceptingMCP()}
			token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
				(*c)["aud"] = []string{"minerva-mcp"}
				(*c)["scp"] = tc.scopes
			})
			req := httptest.NewRequest(http.MethodGet, "/forwardauth", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			if tc.uri != "" {
				req.Header.Set("X-Forwarded-Uri", tc.uri)
			}
			rec := httptest.NewRecorder()

			h.ServeHTTP(rec, req)

			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
			if tc.want != http.StatusOK && rec.Header().Get(forwardauth.HeaderPrincipalID) != "" {
				t.Error("a refused request still carries the principal header")
			}
		})
	}
}

// A gateway token is not limited: the URI does not matter to it.
func TestHandler_ServeHTTP_doesNotLimitGatewayTokens(t *testing.T) {
	rec := serveForwardAuth(t, nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}
