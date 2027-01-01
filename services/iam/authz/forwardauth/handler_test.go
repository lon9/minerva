package forwardauth_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

func TestHandler_ServeHTTP_validTokenReturns200WithPrincipalHeaders(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	h := &forwardauth.Handler{Verifier: v}
	token := signedToken(t, jwt.SigningMethodRS256, key, nil)
	req := httptest.NewRequest(http.MethodGet, "/iam/verify", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get(forwardauth.HeaderPrincipalType); got != "user" {
		t.Fatalf("%s header = %q, want %q", forwardauth.HeaderPrincipalType, got, "user")
	}
	if got := rec.Header().Get(forwardauth.HeaderPrincipalID); got != "user-123" {
		t.Fatalf("%s header = %q, want %q", forwardauth.HeaderPrincipalID, got, "user-123")
	}
}

func TestHandler_ServeHTTP_validServiceAccountTokenSetsServiceAccountHeader(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	h := &forwardauth.Handler{Verifier: v}
	token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
		ext := extClaims(c)
		ext["principal_type"] = "service_account"
		ext["principal_id"] = "sa-456"
	})
	req := httptest.NewRequest(http.MethodGet, "/iam/verify", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get(forwardauth.HeaderPrincipalType); got != "service_account" {
		t.Fatalf("%s header = %q, want %q", forwardauth.HeaderPrincipalType, got, "service_account")
	}
	if got := rec.Header().Get(forwardauth.HeaderPrincipalID); got != "sa-456" {
		t.Fatalf("%s header = %q, want %q", forwardauth.HeaderPrincipalID, got, "sa-456")
	}
}

func TestHandler_ServeHTTP_missingAuthorizationHeaderReturns401(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	h := &forwardauth.Handler{Verifier: v}
	req := httptest.NewRequest(http.MethodGet, "/iam/verify", nil)
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	assertNoPrincipalHeaders(t, rec)
}

func TestHandler_ServeHTTP_nonBearerAuthorizationHeaderReturns401(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	h := &forwardauth.Handler{Verifier: v}
	req := httptest.NewRequest(http.MethodGet, "/iam/verify", nil)
	req.Header.Set("Authorization", "Basic dXNlcjpwYXNz")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	assertNoPrincipalHeaders(t, rec)
}

func TestHandler_ServeHTTP_emptyBearerTokenReturns401(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	h := &forwardauth.Handler{Verifier: v}
	req := httptest.NewRequest(http.MethodGet, "/iam/verify", nil)
	req.Header.Set("Authorization", "Bearer ")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	assertNoPrincipalHeaders(t, rec)
}

func TestHandler_ServeHTTP_invalidTokenReturns401WithoutLeakingPrincipalHeaders(t *testing.T) {
	// Arrange: an expired token is syntactically valid but must still fail
	// verification. The response must not carry stale/partial principal
	// headers alongside the 401.
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	h := &forwardauth.Handler{Verifier: v}
	token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
		delete(*c, "exp")
	})
	req := httptest.NewRequest(http.MethodGet, "/iam/verify", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	assertNoPrincipalHeaders(t, rec)
}

func assertNoPrincipalHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if got := rec.Header().Get(forwardauth.HeaderPrincipalType); got != "" {
		t.Fatalf("%s header = %q, want empty on failure", forwardauth.HeaderPrincipalType, got)
	}
	if got := rec.Header().Get(forwardauth.HeaderPrincipalID); got != "" {
		t.Fatalf("%s header = %q, want empty on failure", forwardauth.HeaderPrincipalID, got)
	}
}
