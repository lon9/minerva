package auth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/sdk/go/auth"
)

func TestGetServiceAccountToken_SendsClientCredentialsGrant(t *testing.T) {
	// Arrange
	var gotGrantType string
	var gotClientID, gotClientSecret string
	var gotOK bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		gotGrantType = r.Form.Get("grant_type")
		gotClientID, gotClientSecret, gotOK = r.BasicAuth()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": "sa-access-token",
			"token_type":   "bearer",
			"expires_in":   600,
		})
	}))
	defer srv.Close()

	cfg := auth.ServiceAccountConfig{
		ClientID:     "sa-client-id",
		ClientSecret: "sa-client-secret",
		TokenURL:     srv.URL,
	}

	// Act
	tok, err := auth.GetServiceAccountToken(context.Background(), cfg)

	// Assert
	if err != nil {
		t.Fatalf("GetServiceAccountToken: %v", err)
	}
	if gotGrantType != "client_credentials" {
		t.Errorf("grant_type = %q, want %q", gotGrantType, "client_credentials")
	}
	if !gotOK || gotClientID != "sa-client-id" || gotClientSecret != "sa-client-secret" {
		t.Errorf("basic auth = (%q, %q, ok=%v), want (%q, %q, ok=true)", gotClientID, gotClientSecret, gotOK, "sa-client-id", "sa-client-secret")
	}
	if tok.AccessToken != "sa-access-token" {
		t.Errorf("tok.AccessToken = %q, want %q", tok.AccessToken, "sa-access-token")
	}
}

func TestGetServiceAccountToken_InvalidCredentialsReturnsError(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"error": "invalid_client"})
	}))
	defer srv.Close()

	cfg := auth.ServiceAccountConfig{
		ClientID:     "sa-client-id",
		ClientSecret: "wrong-secret",
		TokenURL:     srv.URL,
	}

	// Act
	_, err := auth.GetServiceAccountToken(context.Background(), cfg)

	// Assert
	if err == nil {
		t.Fatal("GetServiceAccountToken() with invalid_client: want error, got nil")
	}
}

// audienceStub records the audience form value of every token request and
// answers with a token, so a test can see what the gateway would be asked to accept.
func audienceStub(t *testing.T, got *string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		*got = r.Form.Get("audience")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "sa-access-token", "token_type": "bearer", "expires_in": 600})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestGetServiceAccountToken_RequestsTheGatewayAudienceByDefault(t *testing.T) {
	// Arrange: the gateway rejects a token whose aud lacks "minerva-gateway"
	var gotAudience string
	srv := audienceStub(t, &gotAudience)

	// Act
	_, err := auth.GetServiceAccountToken(context.Background(), auth.ServiceAccountConfig{ClientID: "id", ClientSecret: "secret", TokenURL: srv.URL})

	// Assert
	if err != nil {
		t.Fatalf("GetServiceAccountToken: %v", err)
	}
	if gotAudience != auth.GatewayAudience || auth.GatewayAudience != "minerva-gateway" {
		t.Errorf("audience = %q (GatewayAudience %q), want %q", gotAudience, auth.GatewayAudience, "minerva-gateway")
	}
}

func TestGetServiceAccountToken_AnExplicitAudienceOverridesTheDefault(t *testing.T) {
	// Arrange
	var gotAudience string
	srv := audienceStub(t, &gotAudience)

	// Act
	_, err := auth.GetServiceAccountToken(context.Background(), auth.ServiceAccountConfig{ClientID: "id", ClientSecret: "secret", TokenURL: srv.URL, Audience: "other-audience"})

	// Assert
	if err != nil {
		t.Fatalf("GetServiceAccountToken: %v", err)
	}
	if gotAudience != "other-audience" {
		t.Errorf("audience = %q, want %q", gotAudience, "other-audience")
	}
}
