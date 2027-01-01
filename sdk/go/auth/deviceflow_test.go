package auth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"golang.org/x/oauth2"

	"github.com/lon9/minerva/sdk/go/auth"
)

func TestStartDeviceLogin_RequestsDeviceCodeWithClientIDAndScope(t *testing.T) {
	// Arrange
	var gotClientID string
	var gotScope string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		gotClientID = r.Form.Get("client_id")
		gotScope = r.Form.Get("scope")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"device_code":               "device-code-value",
			"user_code":                 "ABCD-EFGH",
			"verification_uri":          "https://gateway.example/device",
			"verification_uri_complete": "https://gateway.example/device?user_code=ABCD-EFGH",
			"expires_in":                600,
			"interval":                  1,
		})
	}))
	defer srv.Close()

	cfg := auth.DeviceFlowConfig{
		ClientID:      "minerva-cli",
		DeviceAuthURL: srv.URL,
		TokenURL:      srv.URL,
		Scopes:        []string{"openid", "offline_access"},
	}

	// Act
	resp, err := auth.StartDeviceLogin(context.Background(), cfg)

	// Assert
	if err != nil {
		t.Fatalf("StartDeviceLogin: %v", err)
	}
	if gotClientID != "minerva-cli" {
		t.Errorf("request client_id = %q, want %q", gotClientID, "minerva-cli")
	}
	if gotScope != "openid offline_access" {
		t.Errorf("request scope = %q, want %q", gotScope, "openid offline_access")
	}
	if resp.UserCode != "ABCD-EFGH" {
		t.Errorf("resp.UserCode = %q, want %q", resp.UserCode, "ABCD-EFGH")
	}
	if resp.VerificationURI != "https://gateway.example/device" {
		t.Errorf("resp.VerificationURI = %q, want %q", resp.VerificationURI, "https://gateway.example/device")
	}
}

func TestWaitForDeviceLogin_PollsThroughAuthorizationPendingThenSucceeds(t *testing.T) {
	// Arrange
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.Header().Set("Content-Type", "application/json")
		if attempts < 2 {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]any{"error": "authorization_pending"})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "access-token-value",
			"refresh_token": "refresh-token-value",
			"token_type":    "bearer",
			"expires_in":    600,
		})
	}))
	defer srv.Close()

	cfg := auth.DeviceFlowConfig{
		ClientID:      "minerva-cli",
		DeviceAuthURL: srv.URL,
		TokenURL:      srv.URL,
	}
	da := &oauth2.DeviceAuthResponse{DeviceCode: "device-code-value", Interval: 1}

	// Act
	tok, err := auth.WaitForDeviceLogin(context.Background(), cfg, da)

	// Assert
	if err != nil {
		t.Fatalf("WaitForDeviceLogin: %v", err)
	}
	if attempts < 2 {
		t.Errorf("attempts = %d, want at least 2 (one authorization_pending, then success)", attempts)
	}
	if tok.AccessToken != "access-token-value" {
		t.Errorf("tok.AccessToken = %q, want %q", tok.AccessToken, "access-token-value")
	}
	if tok.RefreshToken != "refresh-token-value" {
		t.Errorf("tok.RefreshToken = %q, want %q", tok.RefreshToken, "refresh-token-value")
	}
}

func TestWaitForDeviceLogin_AccessDeniedReturnsError(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"error": "access_denied"})
	}))
	defer srv.Close()

	cfg := auth.DeviceFlowConfig{
		ClientID:      "minerva-cli",
		DeviceAuthURL: srv.URL,
		TokenURL:      srv.URL,
	}
	da := &oauth2.DeviceAuthResponse{DeviceCode: "device-code-value", Interval: 1}

	// Act
	_, err := auth.WaitForDeviceLogin(context.Background(), cfg, da)

	// Assert
	if err == nil {
		t.Fatal("WaitForDeviceLogin() after access_denied: want error, got nil")
	}
}
