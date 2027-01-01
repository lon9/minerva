package hydralogin_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

func TestHydraClient_RevokeUserSessions_revokesConsentTokensAndLoginSession(t *testing.T) {
	// Arrange
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, r.Method+" "+r.URL.Path+"?"+r.URL.Query().Encode())
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	err := c.RevokeUserSessions(context.Background(), "user-1")

	// Assert
	if err != nil {
		t.Fatalf("RevokeUserSessions: %v", err)
	}
	want := []string{
		"DELETE /admin/oauth2/auth/sessions/consent?all=true&subject=user-1",
		"DELETE /admin/oauth2/auth/sessions/login?subject=user-1",
	}
	if len(calls) != len(want) || calls[0] != want[0] || calls[1] != want[1] {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

func TestHydraClient_RevokeUserSessions_failureIsReported(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}
	if err := c.RevokeUserSessions(context.Background(), "user-1"); err == nil {
		t.Fatal("RevokeUserSessions returned nil, want an error")
	}
}

func TestHydraClient_RevokeClientSessionsNamesOnlyThatClient(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Method + " " + r.URL.RequestURI()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	err := (&hydralogin.HydraClient{AdminURL: srv.URL}).RevokeClientSessions(context.Background(), "user-1", "c-1")

	if err != nil {
		t.Fatalf("RevokeClientSessions: %v", err)
	}
	if want := "DELETE /admin/oauth2/auth/sessions/consent?client=c-1&subject=user-1"; got != want {
		t.Errorf("request = %q, want %q", got, want)
	}
}
