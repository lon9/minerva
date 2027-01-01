package forwardauth_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

type fakeRevocations struct {
	revoked bool
	err     error
	asked   []string
}

func (f *fakeRevocations) ClientRevoked(_ context.Context, p rbac.Principal, clientID string) (bool, error) {
	f.asked = append(f.asked, p.ID+"/"+clientID)
	return f.revoked, f.err
}

func TestHandler_ServeHTTP_refusesARemovedMCPClientWithoutCountingIt(t *testing.T) {
	revocations, limiter := &fakeRevocations{revoked: true}, &fakeLimiter{}
	verifier, req := mcpRequest(t, "application/json", mcpClaims)
	rec := httptest.NewRecorder()

	(&forwardauth.Handler{Verifier: verifier, MCPLimiter: limiter, Revocations: revocations}).ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden || rec.Header().Get(forwardauth.HeaderPrincipalID) != "" {
		t.Fatalf("status = %d, principal = %q; want 403 and none", rec.Code, rec.Header().Get(forwardauth.HeaderPrincipalID))
	}
	var body struct{ Code, Message string }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if body.Code != "permission_denied" || !strings.Contains(body.Message, "Stop") {
		t.Errorf("body = %+v; want it to tell the agent to stop", body)
	}
	if len(revocations.asked) != 1 || revocations.asked[0] != "user-123/agent-client" || len(limiter.counted) != 0 {
		t.Errorf("asked = %v, counted = %v", revocations.asked, limiter.counted)
	}
}

func TestHandler_ServeHTTP_refusesMCPCallsWhenRemovalCannotBeChecked(t *testing.T) {
	verifier, req := mcpRequest(t, "application/json", mcpClaims)
	rec := httptest.NewRecorder()

	(&forwardauth.Handler{Verifier: verifier, Revocations: &fakeRevocations{err: errors.New("database down")}}).ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get(forwardauth.HeaderPrincipalID) != "" {
		t.Fatalf("status = %d; want 503 and no principal", rec.Code)
	}
}

// A person's CLI and Console do not depend on the check.
func TestHandler_ServeHTTP_doesNotCheckRemovalOfGatewayTokens(t *testing.T) {
	revocations := &fakeRevocations{revoked: true, err: errors.New("database down")}
	verifier, req := mcpRequest(t, "application/json", nil)
	rec := httptest.NewRecorder()

	(&forwardauth.Handler{Verifier: verifier, Revocations: revocations}).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || len(revocations.asked) != 0 {
		t.Errorf("status = %d, asked = %v; want 200 and nothing asked", rec.Code, revocations.asked)
	}
}
