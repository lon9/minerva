package hydralogin_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/mcpaccess"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

func TestHydraClient_GetLoginRequest_validChallengeReturnsNoError(t *testing.T) {
	// Arrange
	var gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.Query().Get("login_challenge")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"challenge":"login-challenge-123","skip":false}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	skip, subject, err := c.GetLoginRequest(context.Background(), "login-challenge-123")

	// Assert
	if err != nil {
		t.Fatalf("GetLoginRequest returned error: %v", err)
	}
	if skip {
		t.Fatalf("skip = %v, want false", skip)
	}
	if subject != "" {
		t.Fatalf("subject = %q, want empty", subject)
	}
	if want := "/admin/oauth2/auth/requests/login"; gotPath != want {
		t.Fatalf("request path = %q, want %q", gotPath, want)
	}
	if gotQuery != "login-challenge-123" {
		t.Fatalf("login_challenge query = %q, want %q", gotQuery, "login-challenge-123")
	}
}

func TestHydraClient_GetLoginRequest_skipTrueReturnsSkipAndSubject(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"challenge":"login-challenge-123","skip":true,"subject":"user-123"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	skip, subject, err := c.GetLoginRequest(context.Background(), "login-challenge-123")

	// Assert
	if err != nil {
		t.Fatalf("GetLoginRequest returned error: %v", err)
	}
	if !skip {
		t.Fatalf("skip = %v, want true", skip)
	}
	if subject != "user-123" {
		t.Fatalf("subject = %q, want %q", subject, "user-123")
	}
}

func TestHydraClient_GetLoginRequest_expiredChallengeReturnsError(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
		w.Write([]byte(`{"error":"request_gone"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	_, _, err := c.GetLoginRequest(context.Background(), "expired-challenge")

	// Assert
	if err == nil {
		t.Fatalf("GetLoginRequest returned nil error, want error for a 410 Gone response")
	}
}

func TestHydraClient_GetLoginRequest_notFoundChallengeReturnsError(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":"not_found"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	_, _, err := c.GetLoginRequest(context.Background(), "unknown-challenge")

	// Assert
	if err == nil {
		t.Fatalf("GetLoginRequest returned nil error, want error for a 404 response")
	}
}

func TestHydraClient_AcceptLoginRequest_successReturnsRedirectTo(t *testing.T) {
	// Arrange
	var gotMethod, gotPath, gotChallenge string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotChallenge = r.URL.Query().Get("login_challenge")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"redirect_to":"https://minerva.example/oauth2/auth?resume=1"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	redirectTo, err := c.AcceptLoginRequest(context.Background(), "login-challenge-123", "user-1")

	// Assert
	if err != nil {
		t.Fatalf("AcceptLoginRequest returned error: %v", err)
	}
	if want := "https://minerva.example/oauth2/auth?resume=1"; redirectTo != want {
		t.Fatalf("redirectTo = %q, want %q", redirectTo, want)
	}
	if gotMethod != http.MethodPut {
		t.Fatalf("method = %q, want %q", gotMethod, http.MethodPut)
	}
	if want := "/admin/oauth2/auth/requests/login/accept"; gotPath != want {
		t.Fatalf("path = %q, want %q", gotPath, want)
	}
	if gotChallenge != "login-challenge-123" {
		t.Fatalf("login_challenge query = %q, want %q", gotChallenge, "login-challenge-123")
	}
	if gotBody["subject"] != "user-1" {
		t.Fatalf("request body subject = %v, want %q", gotBody["subject"], "user-1")
	}
	if gotBody["remember"] != true {
		t.Fatalf("request body remember = %v, want true (otherwise Hydra never sets a login session cookie, and GetLoginRequest's skip is always false on reload)", gotBody["remember"])
	}
	if want := float64(hydralogin.LoginSessionRememberFor / time.Second); gotBody["remember_for"] != want {
		t.Fatalf("request body remember_for = %v, want %v seconds", gotBody["remember_for"], want)
	}
}

func TestHydraClient_AcceptLoginRequest_hydraErrorReturnsError(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
		w.Write([]byte(`{"error":"request_gone"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	_, err := c.AcceptLoginRequest(context.Background(), "expired-challenge", "user-1")

	// Assert
	if err == nil {
		t.Fatalf("AcceptLoginRequest returned nil error, want error for a 410 Gone response")
	}
}

func TestHydraClient_GetConsentRequest_validChallengeReturnsRequestedScope(t *testing.T) {
	// Arrange
	var gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.Query().Get("consent_challenge")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"challenge":"consent-challenge-123","requested_scope":["openid","offline"],"requested_access_token_audience":["minerva-gateway"]}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	consent, err := c.GetConsentRequest(context.Background(), "consent-challenge-123")
	scope, audience := consent.RequestedScope, consent.RequestedAudience

	// Assert
	if err != nil {
		t.Fatalf("GetConsentRequest returned error: %v", err)
	}
	if want := "/admin/oauth2/auth/requests/consent"; gotPath != want {
		t.Fatalf("request path = %q, want %q", gotPath, want)
	}
	if gotQuery != "consent-challenge-123" {
		t.Fatalf("consent_challenge query = %q, want %q", gotQuery, "consent-challenge-123")
	}
	if want := []string{"openid", "offline"}; !reflect.DeepEqual(scope, want) {
		t.Fatalf("requestedScope = %v, want %v", scope, want)
	}
	if want := []string{"minerva-gateway"}; !reflect.DeepEqual(audience, want) {
		t.Fatalf("requestedAudience = %v, want %v", audience, want)
	}
}

func TestHydraClient_GetConsentRequest_expiredChallengeReturnsError(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
		w.Write([]byte(`{"error":"request_gone"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	_, err := c.GetConsentRequest(context.Background(), "expired-challenge")

	// Assert
	if err == nil {
		t.Fatalf("GetConsentRequest returned nil error, want error for a 410 Gone response")
	}
}

func TestHydraClient_AcceptConsentRequest_successReturnsRedirectTo(t *testing.T) {
	// Arrange
	var gotMethod, gotPath, gotChallenge string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotChallenge = r.URL.Query().Get("consent_challenge")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"redirect_to":"https://minerva.example/oauth2/auth?resume=1"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	redirectTo, err := c.AcceptConsentRequest(context.Background(), "consent-challenge-123", []string{"openid", "offline"}, []string{"minerva-gateway"})

	// Assert
	if err != nil {
		t.Fatalf("AcceptConsentRequest returned error: %v", err)
	}
	if want := "https://minerva.example/oauth2/auth?resume=1"; redirectTo != want {
		t.Fatalf("redirectTo = %q, want %q", redirectTo, want)
	}
	if gotMethod != http.MethodPut {
		t.Fatalf("method = %q, want %q", gotMethod, http.MethodPut)
	}
	if want := "/admin/oauth2/auth/requests/consent/accept"; gotPath != want {
		t.Fatalf("path = %q, want %q", gotPath, want)
	}
	if gotChallenge != "consent-challenge-123" {
		t.Fatalf("consent_challenge query = %q, want %q", gotChallenge, "consent-challenge-123")
	}
	gotScope, ok := gotBody["grant_scope"].([]any)
	if !ok || len(gotScope) != 2 || gotScope[0] != "openid" || gotScope[1] != "offline" {
		t.Fatalf("request body grant_scope = %v, want [openid offline]", gotBody["grant_scope"])
	}
	gotAudience, ok := gotBody["grant_access_token_audience"].([]any)
	if !ok || len(gotAudience) != 1 || gotAudience[0] != "minerva-gateway" {
		t.Fatalf("request body grant_access_token_audience = %v, want [minerva-gateway]", gotBody["grant_access_token_audience"])
	}
}

func TestHydraClient_AcceptConsentRequest_hydraErrorReturnsError(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
		w.Write([]byte(`{"error":"request_gone"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	_, err := c.AcceptConsentRequest(context.Background(), "expired-challenge", []string{"openid"}, nil)

	// Assert
	if err == nil {
		t.Fatalf("AcceptConsentRequest returned nil error, want error for a 410 Gone response")
	}
}

func TestHydraClient_GetLogoutRequest_validChallengeReturnsNoError(t *testing.T) {
	// Arrange
	var gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.Query().Get("logout_challenge")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"subject":"user-1","sid":"session-1"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	err := c.GetLogoutRequest(context.Background(), "logout-challenge-123")

	// Assert
	if err != nil {
		t.Fatalf("GetLogoutRequest returned error: %v", err)
	}
	if want := "/admin/oauth2/auth/requests/logout"; gotPath != want {
		t.Fatalf("request path = %q, want %q", gotPath, want)
	}
	if gotQuery != "logout-challenge-123" {
		t.Fatalf("logout_challenge query = %q, want %q", gotQuery, "logout-challenge-123")
	}
}

func TestHydraClient_GetLogoutRequest_expiredChallengeReturnsError(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
		w.Write([]byte(`{"error":"request_gone"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	err := c.GetLogoutRequest(context.Background(), "expired-challenge")

	// Assert
	if err == nil {
		t.Fatal("GetLogoutRequest returned nil error, want error for a 410 Gone response")
	}
}

func TestHydraClient_AcceptLogoutRequest_successReturnsRedirectTo(t *testing.T) {
	// Arrange
	var gotMethod, gotPath, gotChallenge string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotChallenge = r.URL.Query().Get("logout_challenge")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"redirect_to":"https://minerva.example/oauth2/sessions/logout?resume=1"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	redirectTo, err := c.AcceptLogoutRequest(context.Background(), "logout-challenge-123")

	// Assert
	if err != nil {
		t.Fatalf("AcceptLogoutRequest returned error: %v", err)
	}
	if want := "https://minerva.example/oauth2/sessions/logout?resume=1"; redirectTo != want {
		t.Fatalf("redirectTo = %q, want %q", redirectTo, want)
	}
	if gotMethod != http.MethodPut {
		t.Fatalf("method = %q, want %q", gotMethod, http.MethodPut)
	}
	if want := "/admin/oauth2/auth/requests/logout/accept"; gotPath != want {
		t.Fatalf("path = %q, want %q", gotPath, want)
	}
	if gotChallenge != "logout-challenge-123" {
		t.Fatalf("logout_challenge query = %q, want %q", gotChallenge, "logout-challenge-123")
	}
}

func TestHydraClient_AcceptLogoutRequest_hydraErrorReturnsError(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
		w.Write([]byte(`{"error":"request_gone"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	_, err := c.AcceptLogoutRequest(context.Background(), "expired-challenge")

	// Assert
	if err == nil {
		t.Fatal("AcceptLogoutRequest returned nil error, want error for a 410 Gone response")
	}
}

func TestHydraClient_CreateClient_successReturnsClientIDAndSecret(t *testing.T) {
	// Arrange
	var gotMethod, gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"client_id":"hydra-client-1","client_secret":"s3cr3t"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	clientID, clientSecret, err := c.CreateClient(context.Background(), "", "ci-deployer")

	// Assert
	if err != nil {
		t.Fatalf("CreateClient returned error: %v", err)
	}
	if clientID != "hydra-client-1" || clientSecret != "s3cr3t" {
		t.Fatalf("got clientID=%q clientSecret=%q, want hydra-client-1/s3cr3t", clientID, clientSecret)
	}
	if gotMethod != http.MethodPost {
		t.Fatalf("method = %q, want %q", gotMethod, http.MethodPost)
	}
	if want := "/admin/clients"; gotPath != want {
		t.Fatalf("path = %q, want %q", gotPath, want)
	}
	if gotBody["client_name"] != "ci-deployer" {
		t.Fatalf("request body client_name = %v, want %q", gotBody["client_name"], "ci-deployer")
	}
	grantTypes, ok := gotBody["grant_types"].([]any)
	if !ok || len(grantTypes) != 1 || grantTypes[0] != "client_credentials" {
		t.Fatalf("request body grant_types = %v, want [client_credentials]", gotBody["grant_types"])
	}
	audience, ok := gotBody["audience"].([]any)
	// Hydra grants only the audiences a token request names, so allowing the MCP
	// audience here does not change the Gateway tokens (ADR-0166).
	if !ok || len(audience) != 2 || audience[0] != hydralogin.GatewayAudience || audience[1] != mcpaccess.Audience {
		t.Fatalf("request body audience = %v, want [%s %s]", gotBody["audience"], hydralogin.GatewayAudience, mcpaccess.Audience)
	}
	if want := mcpaccess.ScopeRead + " " + mcpaccess.ScopeWrite; gotBody["scope"] != want {
		t.Fatalf("request body scope = %v, want %q", gotBody["scope"], want)
	}
}

func TestHydraClient_CreateClient_hydraErrorReturnsError(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"error":"internal_server_error"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	_, _, err := c.CreateClient(context.Background(), "", "ci-deployer")

	// Assert
	if err == nil {
		t.Fatalf("CreateClient returned nil error, want error for a 500 response")
	}
}

func TestHydraClient_RotateSecret_successReturnsGeneratedSecret(t *testing.T) {
	// Arrange
	var gotMethod, gotPath string
	var gotBody []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"client_id":"hydra-client-1"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	newSecret, err := c.RotateSecret(context.Background(), "hydra-client-1")

	// Assert
	if err != nil {
		t.Fatalf("RotateSecret returned error: %v", err)
	}
	if gotMethod != http.MethodPatch {
		t.Fatalf("method = %q, want %q", gotMethod, http.MethodPatch)
	}
	if want := "/admin/clients/hydra-client-1"; gotPath != want {
		t.Fatalf("path = %q, want %q", gotPath, want)
	}
	// v26.2.0 has no dedicated rotate-secret endpoint yet (POST
	// /admin/clients/{id}/secrets/rotate 404s, confirmed against a real
	// container), and PATCHing an empty client_secret stores it literally
	// instead of triggering generation (ory/hydra issue #2869) - so
	// RotateSecret must generate the plaintext itself and PATCH that value
	// in, then return the same value it generated rather than trusting
	// Hydra's response to echo it back.
	if len(gotBody) != 1 || gotBody[0]["op"] != "replace" || gotBody[0]["path"] != "/client_secret" {
		t.Fatalf("request body = %v, want a single replace /client_secret patch op", gotBody)
	}
	sentSecret, _ := gotBody[0]["value"].(string)
	if sentSecret == "" {
		t.Fatalf("request body's /client_secret value was empty, want a generated secret")
	}
	if newSecret != sentSecret {
		t.Fatalf("newSecret = %q, want the same value sent to Hydra (%q)", newSecret, sentSecret)
	}
}

func TestHydraClient_RotateSecret_hydraErrorReturnsError(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":"not_found"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	_, err := c.RotateSecret(context.Background(), "unknown-client")

	// Assert
	if err == nil {
		t.Fatalf("RotateSecret returned nil error, want error for a 404 response")
	}
}

func TestHydraClient_DeleteClient_successReturnsNoError(t *testing.T) {
	// Arrange
	var gotMethod, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	err := c.DeleteClient(context.Background(), "hydra-client-1")

	// Assert
	if err != nil {
		t.Fatalf("DeleteClient returned error: %v", err)
	}
	if gotMethod != http.MethodDelete {
		t.Fatalf("method = %q, want %q", gotMethod, http.MethodDelete)
	}
	if want := "/admin/clients/hydra-client-1"; gotPath != want {
		t.Fatalf("path = %q, want %q", gotPath, want)
	}
}

func TestHydraClient_DeleteClient_hydraErrorReturnsError(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":"not_found"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	err := c.DeleteClient(context.Background(), "unknown-client")

	// Assert
	if err == nil {
		t.Fatalf("DeleteClient returned nil error, want error for a 404 response")
	}
}

// recordedUpsertRequest captures one HTTP request newUpsertClientServer saw,
// so tests can assert both the sequence of requests (existence check, then
// create-or-update) and each one's method/path/body.
type recordedUpsertRequest struct {
	Method string
	Path   string
	Body   map[string]any
}

// newUpsertClientServer fakes Hydra's real client-management behavior
// (confirmed against an actual Hydra v2.2.0 container): `GET
// /admin/clients/{id}` reports whether clientID already exists
// (existingClientStatus is http.StatusOK or http.StatusNotFound), and every
// other request (the actual create-or-update) always succeeds. It records
// every request it receives, in order.
func newUpsertClientServer(t *testing.T, existingClientStatus int) (*httptest.Server, *[]recordedUpsertRequest) {
	t.Helper()
	var requests []recordedUpsertRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rr := recordedUpsertRequest{Method: r.Method, Path: r.URL.Path}
		if r.Method != http.MethodGet {
			if err := json.NewDecoder(r.Body).Decode(&rr.Body); err != nil {
				t.Fatalf("decode request body: %v", err)
			}
		}
		requests = append(requests, rr)

		if r.Method == http.MethodGet {
			w.WriteHeader(existingClientStatus)
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"client_id":"x"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &requests
}

func TestHydraClient_RegisterPublicClient_createsWhenClientDoesNotExist(t *testing.T) {
	// Arrange: a real Hydra's PUT /admin/clients/{id} only updates an
	// existing client (404s for an unknown id, confirmed against a real
	// v2.2.0 container) - on a fresh id, RegisterPublicClient must fall
	// back to POST /admin/clients to actually create it.
	srv, requests := newUpsertClientServer(t, http.StatusNotFound)
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	err := c.RegisterPublicClient(context.Background(), "web-console", "Web Console",
		[]string{"https://console.minerva.example/auth/callback"},
		[]string{"https://console.minerva.example/"})

	// Assert
	if err != nil {
		t.Fatalf("RegisterPublicClient returned error: %v", err)
	}
	if len(*requests) != 2 {
		t.Fatalf("got %d requests, want 2 (existence check, then create): %+v", len(*requests), *requests)
	}
	if got := (*requests)[0]; got.Method != http.MethodGet || got.Path != "/admin/clients/web-console" {
		t.Fatalf("first request = %+v, want GET /admin/clients/web-console (existence check)", got)
	}
	create := (*requests)[1]
	if create.Method != http.MethodPost || create.Path != "/admin/clients" {
		t.Fatalf("second request = %+v, want POST /admin/clients (create)", create)
	}
	assertPublicClientBody(t, create.Body, "web-console", "Web Console",
		[]any{"https://console.minerva.example/auth/callback"}, []any{"https://console.minerva.example/"})
}

func TestHydraClient_RegisterPublicClient_updatesWhenClientAlreadyExists(t *testing.T) {
	// Arrange
	srv, requests := newUpsertClientServer(t, http.StatusOK)
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	err := c.RegisterPublicClient(context.Background(), "web-console", "Web Console",
		[]string{"https://console.minerva.example/auth/callback"},
		[]string{"https://console.minerva.example/"})

	// Assert
	if err != nil {
		t.Fatalf("RegisterPublicClient returned error: %v", err)
	}
	if len(*requests) != 2 {
		t.Fatalf("got %d requests, want 2 (existence check, then update): %+v", len(*requests), *requests)
	}
	update := (*requests)[1]
	if update.Method != http.MethodPut || update.Path != "/admin/clients/web-console" {
		t.Fatalf("second request = %+v, want PUT /admin/clients/web-console (update)", update)
	}
	assertPublicClientBody(t, update.Body, "web-console", "Web Console",
		[]any{"https://console.minerva.example/auth/callback"}, []any{"https://console.minerva.example/"})
}

func assertPublicClientBody(t *testing.T, gotBody map[string]any, wantClientID, wantClientName string, wantRedirectURIs, wantPostLogoutURIs []any) {
	t.Helper()
	if gotBody["client_id"] != wantClientID {
		t.Fatalf("request body client_id = %v, want %q", gotBody["client_id"], wantClientID)
	}
	if gotBody["client_name"] != wantClientName {
		t.Fatalf("request body client_name = %v, want %q", gotBody["client_name"], wantClientName)
	}
	if gotBody["token_endpoint_auth_method"] != "none" {
		t.Fatalf("request body token_endpoint_auth_method = %v, want %q (public client, no client_secret)", gotBody["token_endpoint_auth_method"], "none")
	}
	wantGrantTypes := []any{"authorization_code", "refresh_token"}
	if !reflect.DeepEqual(gotBody["grant_types"], wantGrantTypes) {
		t.Fatalf("request body grant_types = %v, want %v", gotBody["grant_types"], wantGrantTypes)
	}
	wantResponseTypes := []any{"code"}
	if !reflect.DeepEqual(gotBody["response_types"], wantResponseTypes) {
		t.Fatalf("request body response_types = %v, want %v", gotBody["response_types"], wantResponseTypes)
	}
	if !reflect.DeepEqual(gotBody["redirect_uris"], wantRedirectURIs) {
		t.Fatalf("request body redirect_uris = %v, want %v", gotBody["redirect_uris"], wantRedirectURIs)
	}
	if !reflect.DeepEqual(gotBody["post_logout_redirect_uris"], wantPostLogoutURIs) {
		t.Fatalf("request body post_logout_redirect_uris = %v, want %v", gotBody["post_logout_redirect_uris"], wantPostLogoutURIs)
	}
	if gotBody["scope"] != "openid offline_access offline" {
		t.Fatalf("request body scope = %v, want %q (openid for ID token verification, offline_access for the refresh_token grant, offline because VS Code's built-in MCP OAuth client requests that literal non-standard scope name instead of offline_access)", gotBody["scope"], "openid offline_access offline")
	}
	wantAudience := []any{hydralogin.GatewayAudience}
	if !reflect.DeepEqual(gotBody["audience"], wantAudience) {
		t.Fatalf("request body audience = %v, want %v (must be requestable so an issued token's aud can satisfy cmd/iam-authz's IAM_AUTHZ_JWT_AUDIENCE)", gotBody["audience"], wantAudience)
	}
}

func TestHydraClient_RegisterPublicClient_hydraErrorReturnsError(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"error":"internal"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	err := c.RegisterPublicClient(context.Background(), "web-console", "Web Console",
		[]string{"https://console.minerva.example/auth/callback"}, nil)

	// Assert
	if err == nil {
		t.Fatalf("RegisterPublicClient returned nil error, want error for a 500 response")
	}
}

func TestHydraClient_RegisterPublicClient_emptyClientIDReturnsErrorWithoutCallingHydra(t *testing.T) {
	// Arrange
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	err := c.RegisterPublicClient(context.Background(), "", "Web Console", []string{"https://console.minerva.example/auth/callback"}, nil)

	// Assert
	if err == nil {
		t.Fatalf("RegisterPublicClient returned nil error, want error for an empty clientID")
	}
	if called {
		t.Fatalf("RegisterPublicClient called Hydra despite an invalid clientID")
	}
}

func TestHydraClient_RegisterPublicClient_noRedirectURIsReturnsErrorWithoutCallingHydra(t *testing.T) {
	// Arrange
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	err := c.RegisterPublicClient(context.Background(), "web-console", "Web Console", nil, nil)

	// Assert
	if err == nil {
		t.Fatalf("RegisterPublicClient returned nil error, want error when no redirect_uris are given")
	}
	if called {
		t.Fatalf("RegisterPublicClient called Hydra despite no redirect_uris")
	}
}

func TestHydraClient_RegisterCLIClient_createsWhenClientDoesNotExist(t *testing.T) {
	// Arrange
	srv, requests := newUpsertClientServer(t, http.StatusNotFound)
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	err := c.RegisterCLIClient(context.Background(), "minerva-cli")

	// Assert
	if err != nil {
		t.Fatalf("RegisterCLIClient returned error: %v", err)
	}
	if len(*requests) != 2 {
		t.Fatalf("got %d requests, want 2 (existence check, then create): %+v", len(*requests), *requests)
	}
	create := (*requests)[1]
	if create.Method != http.MethodPost || create.Path != "/admin/clients" {
		t.Fatalf("second request = %+v, want POST /admin/clients (create)", create)
	}
	assertCLIClientBody(t, create.Body)
}

func TestHydraClient_RegisterCLIClient_updatesWhenClientAlreadyExists(t *testing.T) {
	// Arrange
	srv, requests := newUpsertClientServer(t, http.StatusOK)
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	err := c.RegisterCLIClient(context.Background(), "minerva-cli")

	// Assert
	if err != nil {
		t.Fatalf("RegisterCLIClient returned error: %v", err)
	}
	if len(*requests) != 2 {
		t.Fatalf("got %d requests, want 2 (existence check, then update): %+v", len(*requests), *requests)
	}
	update := (*requests)[1]
	if update.Method != http.MethodPut || update.Path != "/admin/clients/minerva-cli" {
		t.Fatalf("second request = %+v, want PUT /admin/clients/minerva-cli (update)", update)
	}
	assertCLIClientBody(t, update.Body)
}

func assertCLIClientBody(t *testing.T, gotBody map[string]any) {
	t.Helper()
	want := map[string]any{
		"client_id":                  "minerva-cli",
		"token_endpoint_auth_method": "none",
		"grant_types":                []any{"urn:ietf:params:oauth:grant-type:device_code", "refresh_token"},
		"scope":                      "openid offline_access",
		"audience":                   []any{hydralogin.GatewayAudience},
	}
	for k, v := range want {
		if !reflect.DeepEqual(gotBody[k], v) {
			t.Errorf("request body %s = %v, want %v", k, gotBody[k], v)
		}
	}
	// The CLI never uses the authorization code flow, so it has nowhere to redirect.
	if _, ok := gotBody["redirect_uris"]; ok {
		t.Errorf("request body has redirect_uris: %v", gotBody["redirect_uris"])
	}
}

func TestHydraClient_RegisterCLIClient_hydraErrorReturnsError(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"error":"internal"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	err := c.RegisterCLIClient(context.Background(), "minerva-cli")

	// Assert
	if err == nil {
		t.Fatalf("RegisterCLIClient returned nil error, want error for a 500 response")
	}
}

func TestHydraClient_RegisterCLIClient_emptyClientIDReturnsErrorWithoutCallingHydra(t *testing.T) {
	// Arrange
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	err := c.RegisterCLIClient(context.Background(), "")

	// Assert
	if err == nil {
		t.Fatalf("RegisterCLIClient returned nil error, want error for an empty clientID")
	}
	if called {
		t.Fatalf("RegisterCLIClient called Hydra despite an invalid clientID")
	}
}

func TestHydraClient_CreateClient_sendsTheRequestedClientID(t *testing.T) {
	// Arrange
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"client_id":"sa-1","client_secret":"s"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	_, _, err := c.CreateClient(context.Background(), "sa-1", "ci")

	// Assert
	if err != nil || body["client_id"] != "sa-1" {
		t.Fatalf("err=%v body=%v; want client_id sa-1 in the request", err, body)
	}
}

func TestHydraClient_DeleteClient_unknownClientIsErrClientNotFound(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	// Act
	err := c.DeleteClient(context.Background(), "unknown")

	// Assert
	if !errors.Is(err, hydralogin.ErrClientNotFound) {
		t.Fatalf("err = %v, want hydralogin.ErrClientNotFound", err)
	}
}
