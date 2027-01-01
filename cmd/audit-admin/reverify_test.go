package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/tokenverify"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// noReverify leaves the status listener without the token re-verification, so the
// mux tests can exercise the handlers with ForwardAuth's headers alone.
var noReverify connect.ServerInterceptor = func(next connect.ServerFunc) connect.ServerFunc { return next }

type stubVerifier struct{ identity tokenverify.Identity }

func (s stubVerifier) VerifyIdentity(string) (tokenverify.Identity, error) { return s.identity, nil }

// The platform listener re-verifies the caller's token (ADR-0141, IMP-69): the
// operator header alone, without a token that backs it, never reaches a handler.
func TestNewPlatformHTTPMuxRejectsForgedOperatorHeaders(t *testing.T) {
	// Arrange
	mux, err := newPlatformHTTPMux(unimplementedPlatform, unimplementedServiceOperator, caller.ReverifyInterceptor(stubVerifier{
		identity: tokenverify.Identity{Principal: rbac.Principal{ID: "u-1", Type: rbac.PrincipalUser}},
	}))
	if err != nil {
		t.Fatalf("newPlatformHTTPMux: %v", err)
	}
	const path = "/paas.audit.v1.AuditPlatformAdminService/ListPlatformAuditEvents"
	forged := func(withBearer bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(forwardauth.HeaderPrincipalID, "u-1")
		req.Header.Set(forwardauth.HeaderPrincipalType, "user")
		req.Header.Set(forwardauth.HeaderPrincipalOperator, "true")
		if withBearer {
			req.Header.Set("Authorization", "Bearer some.token")
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// Act / Assert
	if rec := forged(false); rec.Code != http.StatusUnauthorized {
		t.Errorf("operator header without a bearer token = %d, want 401", rec.Code)
	}
	if rec := forged(true); rec.Code != http.StatusUnauthorized {
		t.Errorf("operator header on a non-operator token = %d, want 401", rec.Code)
	}
}
