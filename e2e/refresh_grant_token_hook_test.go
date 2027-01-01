package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"testing"

	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
)

// countingTokenHook is a stub Hydra token hook that records every grant type
// it is called for and stamps each response with a monotonically increasing
// hook_seq claim, so a test can tell whether a given access token's claims
// came from a fresh hook call or were carried over from an earlier one.
type countingTokenHook struct {
	mu         sync.Mutex
	grantTypes [][]string
}

func (h *countingTokenHook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Request struct {
			GrantTypes []string `json:"grant_types"`
		} `json:"request"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "malformed token hook request", http.StatusBadRequest)
		return
	}

	h.mu.Lock()
	h.grantTypes = append(h.grantTypes, req.Request.GrantTypes)
	seq := len(h.grantTypes)
	h.mu.Unlock()

	resp := map[string]any{"session": map[string]any{"access_token": map[string]any{
		"principal_type": "user",
		"principal_id":   "hook-stub-user",
		"hook_seq":       fmt.Sprint(seq),
	}}}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (h *countingTokenHook) calls() [][]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.grantTypes)
}

// TestRefreshGrant_ReinvokesTokenHookAndReevaluatesClaims pins the premise
// ADR-0049 depends on (Risks; docs/todo/platform-status-claims-implementation-todo.md
// "前提"): with a real Hydra, the refresh_token grant calls the token hook
// again and the refreshed access token carries the *new* hook response, not
// the claims from the original authorization_code exchange. If this fails,
// revoking Platform Operator would not take effect until the refresh token
// (24h) expires, and ADR-0049 Alternative 2 must be adopted instead.
func TestRefreshGrant_ReinvokesTokenHookAndReevaluatesClaims(t *testing.T) {
	ctx := context.Background()

	pool := dbtest.NewPostgres(t)
	userRepo := repo.NewUserRepository(pool)
	google := newMockGoogleServer(t, e2eGoogleSubject, e2eGoogleEmail)

	iamAdminPort := freePort(t)
	iamAdminBaseURL := fmt.Sprintf("http://127.0.0.1:%d", iamAdminPort)
	tokenHookURL := hydraTokenHookURL(iamAdminPort)

	hydra := startHydra(t, ctx, tokenHookURL, iamAdminBaseURL, "")
	registerHydraClient(t, hydra.AdminBaseURL)

	hook := &countingTokenHook{}
	startIAMAdminWithTokenHook(t, iamAdminPort, hydra.AdminBaseURL, google, userRepo, hook)

	tokens := driveLoginFlowTokens(t, hydra, iamAdminBaseURL, "openid offline_access")
	if tokens.RefreshToken == "" {
		t.Fatal("authorization code exchange returned no refresh_token")
	}

	refreshed := refreshAccessToken(t, hydra, tokens.RefreshToken)

	if got := hookSeqClaim(t, tokens.AccessToken); got != "1" {
		t.Fatalf("initial access token hook_seq = %q, want %q", got, "1")
	}
	if got := hookSeqClaim(t, refreshed); got != "2" {
		t.Errorf("refreshed access token hook_seq = %q, want %q (token hook must be re-run on refresh_token grant)", got, "2")
	}
	calls := hook.calls()
	if len(calls) != 2 || !slices.Contains(calls[1], "refresh_token") {
		t.Errorf("token hook calls = %v, want a second call carrying grant type refresh_token", calls)
	}
}

func refreshAccessToken(t *testing.T, hydra hydraEndpoints, refreshToken string) string {
	t.Helper()
	resp, err := http.PostForm(hydra.PublicBaseURL+"/oauth2/token", url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {e2eHydraClientID},
	})
	if err != nil {
		t.Fatalf("refresh grant: %v", err)
	}
	defer resp.Body.Close()

	var body struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode refresh response: %v", err)
	}
	if resp.StatusCode != http.StatusOK || body.AccessToken == "" {
		t.Fatalf("refresh grant failed: status=%d error=%q", resp.StatusCode, body.Error)
	}
	return body.AccessToken
}

// hookSeqClaim reads ext.hook_seq from token without verifying its signature;
// the signature is irrelevant here, only which hook call produced the claims.
func hookSeqClaim(t *testing.T, token string) string {
	t.Helper()
	claims := jwt.MapClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(token, claims); err != nil {
		t.Fatalf("parse access token: %v", err)
	}
	ext, _ := claims["ext"].(map[string]any)
	seq, _ := ext["hook_seq"].(string)
	return seq
}
