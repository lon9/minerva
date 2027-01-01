package caller

import (
	"errors"
	"net/http"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/tokenverify"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

type fakeVerifier struct {
	identity tokenverify.Identity
	err      error
}

func (f fakeVerifier) VerifyIdentity(string) (tokenverify.Identity, error) {
	return f.identity, f.err
}

func withBearer(h http.Header) http.Header {
	h.Set("Authorization", "Bearer tok")
	return h
}

func TestReverify(t *testing.T) {
	operatorID := tokenverify.Identity{Principal: rbac.Principal{ID: "p-1", Type: rbac.PrincipalUser}, IsOperator: true}
	operatorHeaders := func() http.Header {
		return headers("user", map[string]string{forwardauth.HeaderPrincipalOperator: "true"})
	}
	trustedID := tokenverify.Identity{
		Principal:            rbac.Principal{ID: "p-1", Type: rbac.PrincipalServiceAccount},
		TrustedSystemService: true, ServiceName: "project", ServiceGroup: "project",
	}

	tests := []struct {
		name     string
		verifier fakeVerifier
		header   http.Header
		wantCode connect.Code // 0 = admitted
	}{
		{"operator headers backed by an operator token", fakeVerifier{identity: operatorID}, withBearer(operatorHeaders()), 0},
		{"trusted service headers backed by the same token", fakeVerifier{identity: trustedID}, withBearer(trustedHeaders("project", "project")), 0},
		{"headers without any bearer token are rejected", fakeVerifier{identity: operatorID}, operatorHeaders(), connect.CodeUnauthenticated},
		{"a token that fails verification is rejected", fakeVerifier{err: errors.New("bad signature")}, withBearer(operatorHeaders()), connect.CodeUnauthenticated},
		{"operator header on a non-operator token is rejected",
			fakeVerifier{identity: tokenverify.Identity{Principal: rbac.Principal{ID: "p-1", Type: rbac.PrincipalUser}}},
			withBearer(operatorHeaders()), connect.CodeUnauthenticated},
		{"trusted headers on an untrusted service account token are rejected",
			fakeVerifier{identity: tokenverify.Identity{Principal: rbac.Principal{ID: "p-1", Type: rbac.PrincipalServiceAccount}}},
			withBearer(trustedHeaders("project", "project")), connect.CodeUnauthenticated},
		{"a different principal id is rejected", fakeVerifier{identity: operatorID},
			withBearer(func() http.Header { h := operatorHeaders(); h.Set(forwardauth.HeaderPrincipalID, "p-2"); return h }()),
			connect.CodeUnauthenticated},
		{"a different service group is rejected", fakeVerifier{identity: trustedID}, withBearer(trustedHeaders("project", "storage")), connect.CodeUnauthenticated},
		{"a different service name is rejected", fakeVerifier{identity: trustedID}, withBearer(trustedHeaders("storage", "project")), connect.CodeUnauthenticated},
		{"a token-backed operator with no operator header is rejected (headers stripped)", fakeVerifier{identity: operatorID},
			withBearer(headers("user", nil)), connect.CodeUnauthenticated},
		{"a request without principal headers is rejected", fakeVerifier{identity: operatorID}, withBearer(http.Header{}), connect.CodeUnauthenticated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Reverify(tt.verifier, "", tt.header)
			if tt.wantCode == 0 {
				if err != nil {
					t.Fatalf("Reverify() = %v, want nil", err)
				}
				return
			}
			if got := connect.CodeOf(err); got != tt.wantCode {
				t.Fatalf("Reverify() code = %v (%v), want %v", got, err, tt.wantCode)
			}
		})
	}
}

func TestReverifyInterceptor_UnaryRejectsForgedHeaders(t *testing.T) {
	// Arrange
	interceptor := ReverifyInterceptor(fakeVerifier{identity: tokenverify.Identity{Principal: rbac.Principal{ID: "p-1", Type: rbac.PrincipalUser}}})
	h := http.Header{}
	h.Set(forwardauth.HeaderPrincipalID, "p-1")
	h.Set(forwardauth.HeaderPrincipalType, "user")
	h.Set(forwardauth.HeaderPrincipalOperator, "true")

	// Act
	ran, err := connecttest.Probe(t, "/test.v1.Svc/Op", h, interceptor)

	// Assert
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("forged operator header: code = %v (%v), want Unauthenticated", connect.CodeOf(err), err)
	}
	if ran {
		t.Fatal("the handler ran for a forged request")
	}
}

func TestReverifyInterceptor_NilVerifierPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("ReverifyInterceptor(nil) did not panic")
		}
	}()
	ReverifyInterceptor(nil)
}
