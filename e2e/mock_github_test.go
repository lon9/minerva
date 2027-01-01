package e2e

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

const mockGitHubAccessToken = "gho_mock_access_token"

// mockGitHubServer stands in for a GitHub Enterprise Server instance (the
// adapter's base_url override), serving what hydralogin.GitHubProvider calls:
// the authorize endpoint (redirects straight back with a code, like an
// already-signed-in browser), the access-token endpoint (verifying the PKCE
// verifier against the challenge) and the /user and /user/emails APIs (which
// require the bearer token the token endpoint issued).
type mockGitHubServer struct {
	server *httptest.Server
	userID int64
	email  string

	mu    sync.Mutex
	codes map[string]string // authorization code -> PKCE code_challenge
}

func newMockGitHubServer(t *testing.T, userID int64, email string) *mockGitHubServer {
	t.Helper()
	m := &mockGitHubServer{userID: userID, email: email, codes: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/login/oauth/authorize", m.serveAuthorize)
	mux.HandleFunc("/login/oauth/access_token", m.serveAccessToken)
	mux.HandleFunc("/api/v3/user", m.serveUser)
	mux.HandleFunc("/api/v3/user/emails", m.serveEmails)
	m.server = httptest.NewServer(mux)
	t.Cleanup(m.server.Close)
	return m
}

// loginWiring registers this mock as the only login provider, with id "github".
func (m *mockGitHubServer) loginWiring(t *testing.T, clientID, redirectURL string) (hydralogin.ProviderRegistry, hydralogin.LoginStateCodec) {
	t.Helper()
	provider, err := hydralogin.NewGitHubProvider(hydralogin.GitHubConfig{
		ClientID: clientID, ClientSecret: "e2e-client-secret", RedirectURL: redirectURL,
		BaseURL: m.server.URL, AllowInsecure: true,
	})
	if err != nil {
		t.Fatalf("build mock github provider: %v", err)
	}
	return staticProviderRegistry{"github": provider}, newLoginStateCodec(t)
}

func (m *mockGitHubServer) serveAuthorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256" || q.Get("state") == "" {
		http.Error(w, "authorization request is missing PKCE or state", http.StatusBadRequest)
		return
	}
	code := b64url([]byte(time.Now().Format(time.RFC3339Nano) + q.Get("state")))
	m.mu.Lock()
	m.codes[code] = q.Get("code_challenge")
	m.mu.Unlock()
	target := q.Get("redirect_uri") + "?" + url.Values{"code": {code}, "state": {q.Get("state")}}.Encode()
	http.Redirect(w, r, target, http.StatusFound)
}

func (m *mockGitHubServer) serveAccessToken(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	challenge, ok := m.codes[r.FormValue("code")]
	delete(m.codes, r.FormValue("code"))
	m.mu.Unlock()

	sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
	w.Header().Set("Content-Type", "application/json")
	// Like GitHub, a bad code is HTTP 200 with an "error" field.
	if !ok || b64url(sum[:]) != challenge {
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "bad_verification_code"})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"access_token": mockGitHubAccessToken, "token_type": "bearer"})
}

func (m *mockGitHubServer) authorized(w http.ResponseWriter, r *http.Request) bool {
	if strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") != mockGitHubAccessToken {
		http.Error(w, "bad credentials", http.StatusUnauthorized)
		return false
	}
	return true
}

func (m *mockGitHubServer) serveUser(w http.ResponseWriter, r *http.Request) {
	if !m.authorized(w, r) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"id": m.userID, "login": "e2e-user"})
}

// serveEmails returns a decoy unverified address before the real
// primary+verified one, so the adapter's selection is exercised.
func (m *mockGitHubServer) serveEmails(w http.ResponseWriter, r *http.Request) {
	if !m.authorized(w, r) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode([]map[string]any{
		{"email": "unverified@example.com", "primary": false, "verified": false},
		{"email": m.email, "primary": true, "verified": true},
	})
}
