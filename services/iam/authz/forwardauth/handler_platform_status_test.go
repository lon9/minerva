package forwardauth_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

func serveForwardAuth(t *testing.T, mutate func(*jwt.MapClaims)) *httptest.ResponseRecorder {
	t.Helper()
	key := mustGenerateRSAKey(t)
	h := &forwardauth.Handler{Verifier: newTestVerifier(&key.PublicKey)}
	token := signedToken(t, jwt.SigningMethodRS256, key, mutate)
	req := httptest.NewRequest(http.MethodGet, "/forwardauth", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHandler_ServeHTTP_operatorTokenForwardsOperatorHeader(t *testing.T) {
	// Arrange / Act
	rec := serveForwardAuth(t, func(c *jwt.MapClaims) { extClaims(c)["is_operator"] = true })

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get(forwardauth.HeaderPrincipalOperator); got != "true" {
		t.Errorf("%s = %q, want %q", forwardauth.HeaderPrincipalOperator, got, "true")
	}
}

func TestHandler_ServeHTTP_trustedServiceTokenForwardsTrustedAndServiceNameHeaders(t *testing.T) {
	// Arrange / Act
	rec := serveForwardAuth(t, func(c *jwt.MapClaims) {
		ext := extClaims(c)
		ext["principal_type"] = "service_account"
		ext["principal_id"] = "sa-1"
		ext["trusted_system_service"] = true
		ext["service_name"] = "project"
	})

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get(forwardauth.HeaderPrincipalTrustedSystemService); got != "true" {
		t.Errorf("%s = %q, want %q", forwardauth.HeaderPrincipalTrustedSystemService, got, "true")
	}
	if got := rec.Header().Get(forwardauth.HeaderPrincipalServiceName); got != "project" {
		t.Errorf("%s = %q, want %q", forwardauth.HeaderPrincipalServiceName, got, "project")
	}
	if got := rec.Header().Get(forwardauth.HeaderPrincipalOperator); got != "" {
		t.Errorf("%s = %q, want unset for a service account", forwardauth.HeaderPrincipalOperator, got)
	}
}

func TestHandler_ServeHTTP_tokenWithoutStatusClaimsForwardsNoStatusHeaders(t *testing.T) {
	// Arrange / Act
	rec := serveForwardAuth(t, nil)

	// Assert: unset, not "false" - an absent header is how "not privileged" is expressed
	for _, h := range []string{
		forwardauth.HeaderPrincipalOperator,
		forwardauth.HeaderPrincipalTrustedSystemService,
		forwardauth.HeaderPrincipalServiceName,
	} {
		if _, present := rec.Header()[http.CanonicalHeaderKey(h)]; present {
			t.Errorf("header %s present (%q), want it unset", h, rec.Header().Get(h))
		}
	}
	if got := rec.Header().Get(forwardauth.HeaderPrincipalID); got != "user-123" {
		t.Errorf("%s = %q, want the existing principal headers unchanged", forwardauth.HeaderPrincipalID, got)
	}
}

func TestHandler_ServeHTTP_serviceNameClaimAloneForwardsNoServiceNameHeader(t *testing.T) {
	// Arrange / Act: a tenant SA cannot obtain the header by being named like a trusted service
	rec := serveForwardAuth(t, func(c *jwt.MapClaims) {
		ext := extClaims(c)
		ext["principal_type"] = "service_account"
		ext["principal_id"] = "tenant-sa"
		ext["service_name"] = "project"
	})

	// Assert
	if got := rec.Header().Get(forwardauth.HeaderPrincipalServiceName); got != "" {
		t.Errorf("%s = %q, want unset without trusted_system_service", forwardauth.HeaderPrincipalServiceName, got)
	}
}

func TestHandler_ServeHTTP_forwardsTheTokensClientIDHeader(t *testing.T) {
	// Arrange / Act
	rec := serveForwardAuth(t, func(c *jwt.MapClaims) { (*c)["client_id"] = "web-console" })

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get(forwardauth.HeaderPrincipalClientID); got != "web-console" {
		t.Errorf("%s = %q, want %q", forwardauth.HeaderPrincipalClientID, got, "web-console")
	}
}

func TestHandler_ServeHTTP_tokenWithoutClientIDForwardsNoClientIDHeader(t *testing.T) {
	// Arrange / Act
	rec := serveForwardAuth(t, nil)

	// Assert: unset, so a downstream service can tell "no client" from a real one
	if got := rec.Header().Get(forwardauth.HeaderPrincipalClientID); got != "" {
		t.Errorf("%s = %q, want unset", forwardauth.HeaderPrincipalClientID, got)
	}
}

func TestHandler_ServeHTTP_trustedServiceTokenForwardsServiceGroupHeader(t *testing.T) {
	// Arrange / Act
	rec := serveForwardAuth(t, func(c *jwt.MapClaims) {
		ext := extClaims(c)
		ext["principal_type"] = "service_account"
		ext["principal_id"] = "sa-1"
		ext["trusted_system_service"] = true
		ext["service_group"] = "database"
	})

	// Assert
	if got := rec.Header().Get(forwardauth.HeaderPrincipalServiceGroup); got != "database" {
		t.Errorf("%s = %q, want %q", forwardauth.HeaderPrincipalServiceGroup, got, "database")
	}
}

func TestHandler_ServeHTTP_serviceGroupClaimAloneForwardsNoServiceGroupHeader(t *testing.T) {
	// Arrange / Act
	rec := serveForwardAuth(t, func(c *jwt.MapClaims) {
		ext := extClaims(c)
		ext["principal_type"] = "service_account"
		ext["principal_id"] = "sa-1"
		ext["service_group"] = "database"
	})

	// Assert
	if got := rec.Header().Get(forwardauth.HeaderPrincipalServiceGroup); got != "" {
		t.Errorf("%s = %q, want unset without trusted_system_service", forwardauth.HeaderPrincipalServiceGroup, got)
	}
}
