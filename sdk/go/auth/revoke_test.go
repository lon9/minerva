package auth_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/sdk/go/auth"
)

func TestRevokeToken_PostsTokenAndClientIDToRevocationEndpoint(t *testing.T) {
	// Arrange
	var gotToken, gotClientID, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		gotToken = r.Form.Get("token")
		gotClientID = r.Form.Get("client_id")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// Act
	err := auth.RevokeToken(context.Background(), srv.URL, "minerva-cli", "refresh-token-value")

	// Assert
	if err != nil {
		t.Fatalf("RevokeToken: %v", err)
	}
	if gotMethod != http.MethodPost {
		t.Errorf("method = %q, want %q (RFC 7009)", gotMethod, http.MethodPost)
	}
	if gotToken != "refresh-token-value" {
		t.Errorf("request token = %q, want %q", gotToken, "refresh-token-value")
	}
	if gotClientID != "minerva-cli" {
		t.Errorf("request client_id = %q, want %q", gotClientID, "minerva-cli")
	}
}

func TestRevokeToken_ServerErrorReturnsError(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	// Act
	err := auth.RevokeToken(context.Background(), srv.URL, "minerva-cli", "refresh-token-value")

	// Assert
	if err == nil {
		t.Fatal("RevokeToken() with a 500 response: want error, got nil")
	}
}
