package auth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lon9/minerva/sdk/go/auth"
)

func tokenEndpointStub(t *testing.T, handle func(w http.ResponseWriter, r *http.Request)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(handle))
	t.Cleanup(srv.Close)
	return srv
}

func TestResolver_Token_UsesExplicitServiceAccountConfig(t *testing.T) {
	// Arrange
	srv := tokenEndpointStub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "sa-token", "expires_in": 600})
	})
	r := &auth.Resolver{
		ServiceAccount: &auth.ServiceAccountConfig{ClientID: "sa-id", ClientSecret: "sa-secret", TokenURL: srv.URL},
	}

	// Act
	tok, err := r.Token(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if tok != "sa-token" {
		t.Errorf("Token() = %q, want %q", tok, "sa-token")
	}
}

func TestResolver_Token_UsesServiceAccountEnvVarsWhenNoExplicitConfig(t *testing.T) {
	// Arrange
	srv := tokenEndpointStub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "env-sa-token", "expires_in": 600})
	})
	t.Setenv("MINERVA_SERVICE_ACCOUNT_CLIENT_ID", "env-client-id")
	t.Setenv("MINERVA_SERVICE_ACCOUNT_CLIENT_SECRET", "env-client-secret")
	r := &auth.Resolver{DeviceFlowTokenURL: srv.URL}

	// Act
	tok, err := r.Token(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if tok != "env-sa-token" {
		t.Errorf("Token() = %q, want %q", tok, "env-sa-token")
	}
}

func TestResolver_Token_ExplicitServiceAccountTakesPriorityOverEnvVars(t *testing.T) {
	// Arrange
	explicitSrv := tokenEndpointStub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "explicit-token", "expires_in": 600})
	})
	envSrv := tokenEndpointStub(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("env var service account token endpoint should not be called when an explicit config is set")
		w.WriteHeader(http.StatusInternalServerError)
	})
	t.Setenv("MINERVA_SERVICE_ACCOUNT_CLIENT_ID", "env-client-id")
	t.Setenv("MINERVA_SERVICE_ACCOUNT_CLIENT_SECRET", "env-client-secret")
	r := &auth.Resolver{
		ServiceAccount:     &auth.ServiceAccountConfig{ClientID: "sa-id", ClientSecret: "sa-secret", TokenURL: explicitSrv.URL},
		DeviceFlowTokenURL: envSrv.URL,
	}

	// Act
	tok, err := r.Token(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if tok != "explicit-token" {
		t.Errorf("Token() = %q, want %q", tok, "explicit-token")
	}
}

func TestResolver_Token_UsesPersistedServiceAccountFromStoreOverUserFallback(t *testing.T) {
	// Arrange
	srv := tokenEndpointStub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "persisted-sa-token", "expires_in": 600})
	})
	store := &auth.Store{Path: filepath.Join(t.TempDir(), "credentials.json")}
	if err := store.Save("default", auth.Credentials{
		ServiceAccountClientID:     "persisted-sa-id",
		ServiceAccountClientSecret: "persisted-sa-secret",
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	r := &auth.Resolver{Profile: "default", Store: store, DeviceFlowTokenURL: srv.URL}

	// Act
	tok, err := r.Token(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if tok != "persisted-sa-token" {
		t.Errorf("Token() = %q, want %q", tok, "persisted-sa-token")
	}
}

func TestResolver_Token_ReusesCachedUserAccessTokenWithoutRefreshing(t *testing.T) {
	// Arrange
	refreshCalls := int32(0)
	srv := tokenEndpointStub(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&refreshCalls, 1)
		w.WriteHeader(http.StatusInternalServerError)
	})
	store := &auth.Store{Path: filepath.Join(t.TempDir(), "credentials.json")}
	if err := store.Save("default", auth.Credentials{
		RefreshToken: "refresh-token",
		AccessToken:  "cached-access-token",
		Expiry:       time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	r := &auth.Resolver{Profile: "default", Store: store, DeviceFlowTokenURL: srv.URL, DeviceFlowClientID: "minerva-cli"}

	// Act
	tok, err := r.Token(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if tok != "cached-access-token" {
		t.Errorf("Token() = %q, want %q", tok, "cached-access-token")
	}
	if calls := atomic.LoadInt32(&refreshCalls); calls != 0 {
		t.Errorf("refresh endpoint called %d times, want 0 (cached token is still valid)", calls)
	}
}

func TestResolver_Token_RefreshesExpiredUserTokenAndPersistsIt(t *testing.T) {
	// Arrange
	var gotGrantType, gotRefreshToken string
	srv := tokenEndpointStub(t, func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		gotGrantType = r.Form.Get("grant_type")
		gotRefreshToken = r.Form.Get("refresh_token")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "refreshed-access-token",
			"refresh_token": "rotated-refresh-token",
			"expires_in":    600,
		})
	})
	store := &auth.Store{Path: filepath.Join(t.TempDir(), "credentials.json")}
	if err := store.Save("default", auth.Credentials{
		RefreshToken: "old-refresh-token",
		AccessToken:  "expired-access-token",
		Expiry:       time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	r := &auth.Resolver{Profile: "default", Store: store, DeviceFlowTokenURL: srv.URL, DeviceFlowClientID: "minerva-cli"}

	// Act
	tok, err := r.Token(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if tok != "refreshed-access-token" {
		t.Errorf("Token() = %q, want %q", tok, "refreshed-access-token")
	}
	if gotGrantType != "refresh_token" {
		t.Errorf("grant_type = %q, want %q", gotGrantType, "refresh_token")
	}
	if gotRefreshToken != "old-refresh-token" {
		t.Errorf("request refresh_token = %q, want %q", gotRefreshToken, "old-refresh-token")
	}

	persisted, err := store.Load("default")
	if err != nil {
		t.Fatalf("Load after refresh: %v", err)
	}
	if persisted.AccessToken != "refreshed-access-token" {
		t.Errorf("persisted.AccessToken = %q, want %q", persisted.AccessToken, "refreshed-access-token")
	}
	if persisted.RefreshToken != "rotated-refresh-token" {
		t.Errorf("persisted.RefreshToken = %q, want %q (rotated refresh token persisted)", persisted.RefreshToken, "rotated-refresh-token")
	}
}

func TestResolver_Token_KeepsOldRefreshTokenWhenServerDoesNotRotateIt(t *testing.T) {
	// Arrange
	srv := tokenEndpointStub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": "refreshed-access-token",
			"expires_in":   600,
			// no refresh_token in the response: Hydra does not always rotate it.
		})
	})
	store := &auth.Store{Path: filepath.Join(t.TempDir(), "credentials.json")}
	if err := store.Save("default", auth.Credentials{
		RefreshToken: "stable-refresh-token",
		Expiry:       time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	r := &auth.Resolver{Profile: "default", Store: store, DeviceFlowTokenURL: srv.URL, DeviceFlowClientID: "minerva-cli"}

	// Act
	if _, err := r.Token(context.Background()); err != nil {
		t.Fatalf("Token: %v", err)
	}

	// Assert
	persisted, err := store.Load("default")
	if err != nil {
		t.Fatalf("Load after refresh: %v", err)
	}
	if persisted.RefreshToken != "stable-refresh-token" {
		t.Errorf("persisted.RefreshToken = %q, want %q (unchanged when the server omits refresh_token)", persisted.RefreshToken, "stable-refresh-token")
	}
}

func TestResolver_Token_ConcurrentRefreshesShareOneUnderlyingRequest(t *testing.T) {
	// Arrange
	refreshCalls := int32(0)
	srv := tokenEndpointStub(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&refreshCalls, 1)
		time.Sleep(20 * time.Millisecond) // widen the race window
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "refreshed-access-token",
			"refresh_token": "rotated-refresh-token",
			"expires_in":    600,
		})
	})
	store := &auth.Store{Path: filepath.Join(t.TempDir(), "credentials.json")}
	if err := store.Save("default", auth.Credentials{
		RefreshToken: "old-refresh-token",
		Expiry:       time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	r := &auth.Resolver{Profile: "default", Store: store, DeviceFlowTokenURL: srv.URL, DeviceFlowClientID: "minerva-cli"}

	// Act: fire many concurrent Token() calls against the same expired credential.
	const goroutines = 20
	var wg sync.WaitGroup
	errs := make([]error, goroutines)
	for i := range goroutines {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = r.Token(context.Background())
		}(i)
	}
	wg.Wait()

	// Assert
	for i, err := range errs {
		if err != nil {
			t.Fatalf("Token() [%d]: %v", i, err)
		}
	}
	if calls := atomic.LoadInt32(&refreshCalls); calls != 1 {
		t.Errorf("refresh endpoint called %d times, want 1 (single-flighted, design doc 4.3 章)", calls)
	}
}

func TestResolver_Token_NoCredentialsConfiguredReturnsHelpfulError(t *testing.T) {
	// Arrange
	r := &auth.Resolver{}

	// Act
	_, err := r.Token(context.Background())

	// Assert
	if err == nil {
		t.Fatal("Token() with no credentials configured: want error, got nil")
	}
}

func TestResolver_Token_ServiceAccountTokenRequestCarriesTheGatewayAudience(t *testing.T) {
	// Arrange: without aud=minerva-gateway every API call answers 401
	var gotAudience string
	srv := tokenEndpointStub(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotAudience = r.Form.Get("audience")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "sa-token", "expires_in": 600})
	})
	r := &auth.Resolver{ServiceAccount: &auth.ServiceAccountConfig{ClientID: "sa-id", ClientSecret: "sa-secret", TokenURL: srv.URL}}

	// Act
	_, err := r.Token(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if gotAudience != auth.GatewayAudience {
		t.Errorf("audience = %q, want %q", gotAudience, auth.GatewayAudience)
	}
}
