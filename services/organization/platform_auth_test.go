package organization

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/tokenverify"
)

// fakeIdentityVerifier records the token it was asked to verify and returns
// the canned identity/error, standing in for *tokenverify.Verifier -
// mirrors pkg/caller/caller_test.go's identically-shaped fakeVerifier.
type fakeIdentityVerifier struct {
	identity tokenverify.Identity
	err      error
	gotToken string
}

func (f *fakeIdentityVerifier) VerifyIdentity(token string) (tokenverify.Identity, error) {
	f.gotToken = token
	return f.identity, f.err
}

const checkMembershipProcedure = "/paas.organization.v1.OrganizationPlatformAdminService/CheckMembership"

func bearerHeaders(authorization string) http.Header {
	h := http.Header{}
	if authorization != "" {
		h.Set("Authorization", authorization)
	}
	return h
}

func TestNewPlatformAuthInterceptor_AttachesTheVerifiedCallerToContextForTheHandler(t *testing.T) {
	// Arrange
	verifier := &fakeIdentityVerifier{identity: tokenverify.Identity{
		Principal:            rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "project-service-sa"},
		TrustedSystemService: true,
		ServiceName:          "project",
	}}
	interceptor := NewPlatformAuthInterceptor(verifier)
	var sawCaller bool
	var sawTrusted bool
	handle := func(ctx context.Context) error {
		c, ok := callerFromContext(ctx)
		sawCaller = ok
		sawTrusted = c.IsTrustedSystemService
		return nil
	}

	// Act
	_, err := connecttest.Serve(t, checkMembershipProcedure, bearerHeaders("Bearer good-token"), handle, interceptor)

	// Assert
	if err != nil {
		t.Fatalf("interceptor: %v", err)
	}
	if verifier.gotToken != "good-token" {
		t.Fatalf("verifier called with token %q, want good-token", verifier.gotToken)
	}
	if !sawCaller {
		t.Fatalf("handler saw no Caller in context")
	}
	if !sawTrusted {
		t.Fatalf("handler's Caller.IsTrustedSystemService = false, want true")
	}
}

func TestNewPlatformAuthInterceptor_RefusesBeforeTheHandlerRuns(t *testing.T) {
	tests := []struct {
		name          string
		verifier      *fakeIdentityVerifier
		authorization string
	}{
		{"a missing Authorization header", &fakeIdentityVerifier{}, ""},
		{"an Authorization header with no bearer scheme", &fakeIdentityVerifier{}, "not-a-bearer-token"},
		{"a token the verifier refuses", &fakeIdentityVerifier{err: errors.New("bad signature")}, "Bearer bad-token"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			interceptor := NewPlatformAuthInterceptor(tt.verifier)

			// Act
			ran, err := connecttest.Probe(t, checkMembershipProcedure, bearerHeaders(tt.authorization), interceptor)

			// Assert
			if connect.CodeOf(err) != connect.CodeUnauthenticated {
				t.Fatalf("code = %v, want CodeUnauthenticated", connect.CodeOf(err))
			}
			if ran {
				t.Fatal("handler ran for a refused caller")
			}
		})
	}
}

func TestNewPlatformAuthInterceptor_PanicsOnANilVerifier(t *testing.T) {
	// Arrange
	defer func() {
		if recover() == nil {
			t.Fatal("NewPlatformAuthInterceptor(nil) did not panic")
		}
	}()

	// Act
	NewPlatformAuthInterceptor(nil)
}
