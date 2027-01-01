package caller_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/tokenverify"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

func headers(kv ...string) http.Header {
	h := http.Header{}
	for i := 0; i < len(kv); i += 2 {
		h.Set(kv[i], kv[i+1])
	}
	return h
}

func requireCode(t *testing.T, err error, want connect.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("err = nil, want connect code %v", want)
	}
	var ce *connect.Error
	if !errors.As(err, &ce) {
		t.Fatalf("err = %v (%T), want *connect.Error", err, err)
	}
	if ce.Code() != want {
		t.Fatalf("code = %v, want %v (err: %v)", ce.Code(), want, err)
	}
}

func TestFromHeaders_resolvesUserPrincipal(t *testing.T) {
	// Arrange
	h := headers(forwardauth.HeaderPrincipalType, "user", forwardauth.HeaderPrincipalID, "user-1")

	// Act
	c, err := caller.FromHeaders(h)

	// Assert
	if err != nil {
		t.Fatalf("FromHeaders: %v", err)
	}
	if c.Principal != (rbac.Principal{Type: rbac.PrincipalUser, ID: "user-1"}) {
		t.Errorf("Principal = %+v", c.Principal)
	}
	if c.IsOperator || c.IsTrustedSystemService || c.ServiceName != "" {
		t.Errorf("caller = %+v, want no platform status without status headers", c)
	}
}

func TestFromHeaders_resolvesServiceAccountPrincipal(t *testing.T) {
	// Arrange
	h := headers(forwardauth.HeaderPrincipalType, "service_account", forwardauth.HeaderPrincipalID, "sa-1")

	// Act
	c, err := caller.FromHeaders(h)

	// Assert
	if err != nil {
		t.Fatalf("FromHeaders: %v", err)
	}
	if c.Principal != (rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-1"}) {
		t.Errorf("Principal = %+v", c.Principal)
	}
}

func TestFromHeaders_failsClosedOnMissingOrUnrecognizedPrincipalHeaders(t *testing.T) {
	tests := []struct {
		name string
		h    http.Header
	}{
		{"no headers", headers()},
		{"missing id", headers(forwardauth.HeaderPrincipalType, "user")},
		{"missing type", headers(forwardauth.HeaderPrincipalID, "user-1")},
		{"unrecognized type", headers(forwardauth.HeaderPrincipalType, "group", forwardauth.HeaderPrincipalID, "g-1")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			_, err := caller.FromHeaders(tc.h)

			// Assert
			requireCode(t, err, connect.CodeUnauthenticated)
		})
	}
}

func TestFromHeaders_readsPlatformStatusHeaders(t *testing.T) {
	t.Run("operator", func(t *testing.T) {
		c, err := caller.FromHeaders(headers(
			forwardauth.HeaderPrincipalType, "user", forwardauth.HeaderPrincipalID, "op-1",
			forwardauth.HeaderPrincipalOperator, "true"))
		if err != nil {
			t.Fatalf("FromHeaders: %v", err)
		}
		if !c.IsOperator {
			t.Error("IsOperator = false, want true")
		}
	})
	t.Run("trusted system service", func(t *testing.T) {
		c, err := caller.FromHeaders(headers(
			forwardauth.HeaderPrincipalType, "service_account", forwardauth.HeaderPrincipalID, "sa-1",
			forwardauth.HeaderPrincipalTrustedSystemService, "true",
			forwardauth.HeaderPrincipalServiceName, "project"))
		if err != nil {
			t.Fatalf("FromHeaders: %v", err)
		}
		if !c.IsTrustedSystemService || c.ServiceName != "project" {
			t.Errorf("caller = %+v, want trusted with service name project", c)
		}
	})
}

func TestFromHeaders_serviceGroupIsReadOnlyForTrustedSystemServices(t *testing.T) {
	trusted, err := caller.FromHeaders(headers(
		forwardauth.HeaderPrincipalType, "service_account", forwardauth.HeaderPrincipalID, "sa-1",
		forwardauth.HeaderPrincipalTrustedSystemService, "true",
		forwardauth.HeaderPrincipalServiceGroup, "database"))
	if err != nil {
		t.Fatalf("FromHeaders: %v", err)
	}
	if trusted.ServiceGroup != "database" {
		t.Errorf("trusted ServiceGroup = %q, want database", trusted.ServiceGroup)
	}

	untrusted, err := caller.FromHeaders(headers(
		forwardauth.HeaderPrincipalType, "service_account", forwardauth.HeaderPrincipalID, "sa-1",
		forwardauth.HeaderPrincipalServiceGroup, "database"))
	if err != nil {
		t.Fatalf("FromHeaders: %v", err)
	}
	if untrusted.ServiceGroup != "" {
		t.Errorf("untrusted ServiceGroup = %q, want empty", untrusted.ServiceGroup)
	}
}

func TestFromHeaders_onlyTheExactValueTrueGrantsStatus(t *testing.T) {
	for _, v := range []string{"", "false", "1", "True", "TRUE", "yes", " true"} {
		t.Run("operator="+v, func(t *testing.T) {
			c, err := caller.FromHeaders(headers(
				forwardauth.HeaderPrincipalType, "user", forwardauth.HeaderPrincipalID, "u-1",
				forwardauth.HeaderPrincipalOperator, v))
			if err != nil {
				t.Fatalf("FromHeaders: %v", err)
			}
			if c.IsOperator {
				t.Errorf("IsOperator = true for header value %q", v)
			}
		})
	}
}

func TestFromHeaders_ignoresStatusHeadersThatDoNotMatchThePrincipalType(t *testing.T) {
	t.Run("operator header on a service account", func(t *testing.T) {
		c, _ := caller.FromHeaders(headers(
			forwardauth.HeaderPrincipalType, "service_account", forwardauth.HeaderPrincipalID, "sa-1",
			forwardauth.HeaderPrincipalOperator, "true"))
		if c.IsOperator {
			t.Error("IsOperator = true for a service account")
		}
	})
	t.Run("trusted header on a user", func(t *testing.T) {
		c, _ := caller.FromHeaders(headers(
			forwardauth.HeaderPrincipalType, "user", forwardauth.HeaderPrincipalID, "u-1",
			forwardauth.HeaderPrincipalTrustedSystemService, "true",
			forwardauth.HeaderPrincipalServiceName, "project"))
		if c.IsTrustedSystemService || c.ServiceName != "" {
			t.Errorf("caller = %+v, want no trusted status for a user", c)
		}
	})
}

func TestFromHeaders_serviceNameWithoutTrustedHeaderIsDropped(t *testing.T) {
	// Arrange / Act
	c, err := caller.FromHeaders(headers(
		forwardauth.HeaderPrincipalType, "service_account", forwardauth.HeaderPrincipalID, "tenant-sa",
		forwardauth.HeaderPrincipalServiceName, "project"))

	// Assert
	if err != nil {
		t.Fatalf("FromHeaders: %v", err)
	}
	if c.ServiceName != "" {
		t.Errorf("ServiceName = %q, want empty: the name alone is never trusted", c.ServiceName)
	}
}

type fakeVerifier struct {
	identity tokenverify.Identity
	err      error
	gotToken string
}

func (f *fakeVerifier) VerifyIdentity(token string) (tokenverify.Identity, error) {
	f.gotToken = token
	return f.identity, f.err
}

func TestFromToken_buildsCallerFromVerifiedIdentity(t *testing.T) {
	// Arrange
	v := &fakeVerifier{identity: tokenverify.Identity{
		Principal:            rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-1"},
		TrustedSystemService: true,
		ServiceName:          "audit-writer",
	}}

	// Act
	c, err := caller.FromToken(v, "tok")

	// Assert
	if err != nil {
		t.Fatalf("FromToken: %v", err)
	}
	if v.gotToken != "tok" {
		t.Errorf("verified token = %q, want %q", v.gotToken, "tok")
	}
	want := caller.Caller{
		Principal:              rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-1"},
		IsTrustedSystemService: true,
		ServiceName:            "audit-writer",
	}
	if c != want {
		t.Errorf("caller = %+v, want %+v", c, want)
	}
}

func TestFromToken_verificationFailureIsUnauthenticated(t *testing.T) {
	// Arrange
	v := &fakeVerifier{err: errors.New("bad signature")}

	// Act
	c, err := caller.FromToken(v, "tok")

	// Assert
	requireCode(t, err, connect.CodeUnauthenticated)
	if c != (caller.Caller{}) {
		t.Errorf("caller = %+v, want zero value alongside an error", c)
	}
}

func operatorCaller() caller.Caller {
	return caller.Caller{Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: "op-1"}, IsOperator: true}
}

func trustedCaller() caller.Caller {
	return caller.Caller{
		Principal:              rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-1"},
		IsTrustedSystemService: true,
		ServiceName:            "project",
	}
}

func plainUser() caller.Caller {
	return caller.Caller{Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: "u-1"}}
}

func plainServiceAccount() caller.Caller {
	return caller.Caller{Principal: rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "tenant-sa"}}
}

func TestCaller_RequireOperator(t *testing.T) {
	if err := operatorCaller().RequireOperator(); err != nil {
		t.Errorf("operator: %v, want allowed", err)
	}
	for name, c := range map[string]caller.Caller{"plain user": plainUser(), "trusted service": trustedCaller(), "zero value": {}} {
		t.Run(name, func(t *testing.T) {
			requireCode(t, c.RequireOperator(), connect.CodePermissionDenied)
		})
	}
}

func TestCaller_RequireTrustedSystemService(t *testing.T) {
	if err := trustedCaller().RequireTrustedSystemService(); err != nil {
		t.Errorf("trusted service: %v, want allowed", err)
	}
	// A user is always rejected, even one that (impossibly) carries the flag.
	flaggedUser := caller.Caller{Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: "u-1"}, IsTrustedSystemService: true}
	for name, c := range map[string]caller.Caller{"operator": operatorCaller(), "tenant service account": plainServiceAccount(), "flagged user": flaggedUser, "zero value": {}} {
		t.Run(name, func(t *testing.T) {
			requireCode(t, c.RequireTrustedSystemService(), connect.CodePermissionDenied)
		})
	}
}

func TestCaller_RequireOperatorOrTrustedSystemService(t *testing.T) {
	for name, c := range map[string]caller.Caller{"operator": operatorCaller(), "trusted service": trustedCaller()} {
		t.Run(name, func(t *testing.T) {
			if err := c.RequireOperatorOrTrustedSystemService(); err != nil {
				t.Errorf("%v, want allowed", err)
			}
		})
	}
	for name, c := range map[string]caller.Caller{"plain user": plainUser(), "tenant service account": plainServiceAccount(), "zero value": {}} {
		t.Run(name, func(t *testing.T) {
			requireCode(t, c.RequireOperatorOrTrustedSystemService(), connect.CodePermissionDenied)
		})
	}
}

func TestFromHeaders_readsTheClientIDForEitherPrincipalType(t *testing.T) {
	tests := []struct {
		name          string
		principalType string
	}{
		{"a user", "user"},
		{"a service account", "service_account"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			h := headers(
				forwardauth.HeaderPrincipalType, tt.principalType,
				forwardauth.HeaderPrincipalID, "p-1",
				forwardauth.HeaderPrincipalClientID, "mcp-client",
			)

			// Act
			c, err := caller.FromHeaders(h)

			// Assert
			if err != nil {
				t.Fatalf("FromHeaders: %v", err)
			}
			if c.ClientID != "mcp-client" {
				t.Errorf("ClientID = %q, want %q", c.ClientID, "mcp-client")
			}
		})
	}
}

func TestFromHeaders_clientIDIsEmptyWhenTheHeaderIsAbsent(t *testing.T) {
	// Arrange
	h := headers(forwardauth.HeaderPrincipalType, "user", forwardauth.HeaderPrincipalID, "u-1")

	// Act
	c, err := caller.FromHeaders(h)

	// Assert
	if err != nil {
		t.Fatalf("FromHeaders: %v", err)
	}
	if c.ClientID != "" {
		t.Errorf("ClientID = %q, want empty", c.ClientID)
	}
}

func TestPrincipalIDFromContext_resolvesTheCallerID(t *testing.T) {
	// Arrange
	h := headers(forwardauth.HeaderPrincipalType, "user", forwardauth.HeaderPrincipalID, "user-1")

	// Act
	id, err := caller.PrincipalIDFromContext(connecttest.Context(t, h))

	// Assert
	if err != nil {
		t.Fatalf("PrincipalIDFromContext: %v", err)
	}
	if id != "user-1" {
		t.Errorf("id = %q, want %q", id, "user-1")
	}
}

func TestFromContext_failsClosedWithoutACall(t *testing.T) {
	// A context that no server produced carries no headers to build an identity
	// from; there is deliberately no way to inject one.
	_, err := caller.FromContext(context.Background())
	requireCode(t, err, connect.CodeUnauthenticated)
}

func TestPrincipalIDFromContext_failsClosedOnAMissingPrincipalHeader(t *testing.T) {
	_, err := caller.PrincipalIDFromContext(connecttest.Context(t, headers()))
	requireCode(t, err, connect.CodeUnauthenticated)
}

func TestRequireOperatorFromContext_admitsAnOperator(t *testing.T) {
	// Arrange
	h := headers(forwardauth.HeaderPrincipalType, "user", forwardauth.HeaderPrincipalID, "op-1",
		forwardauth.HeaderPrincipalOperator, "true")

	// Act & Assert
	if err := caller.RequireOperatorFromContext(connecttest.Context(t, h)); err != nil {
		t.Errorf("RequireOperatorFromContext: %v, want allowed", err)
	}
}

func TestRequireOperatorFromContext_deniesANonOperator(t *testing.T) {
	// Arrange
	h := headers(forwardauth.HeaderPrincipalType, "user", forwardauth.HeaderPrincipalID, "user-1")

	// Act & Assert
	requireCode(t, caller.RequireOperatorFromContext(connecttest.Context(t, h)), connect.CodePermissionDenied)
}

func TestRequireOperatorFromContext_failsClosedOnAMissingPrincipalHeader(t *testing.T) {
	requireCode(t, caller.RequireOperatorFromContext(connecttest.Context(t, headers())), connect.CodeUnauthenticated)
}

func TestRequireOperatorOrTrustedSystemServiceFromContext(t *testing.T) {
	tests := []struct {
		name string
		h    http.Header
		want connect.Code // 0 = admitted
	}{
		{"operator", headers(forwardauth.HeaderPrincipalType, "user", forwardauth.HeaderPrincipalID, "op-1",
			forwardauth.HeaderPrincipalOperator, "true"), 0},
		{"trusted system service", headers(forwardauth.HeaderPrincipalType, "service_account", forwardauth.HeaderPrincipalID, "sa-1",
			forwardauth.HeaderPrincipalTrustedSystemService, "true"), 0},
		{"plain user", headers(forwardauth.HeaderPrincipalType, "user", forwardauth.HeaderPrincipalID, "user-1"), connect.CodePermissionDenied},
		{"tenant service account", headers(forwardauth.HeaderPrincipalType, "service_account", forwardauth.HeaderPrincipalID, "sa-2"), connect.CodePermissionDenied},
		{"no principal", headers(), connect.CodeUnauthenticated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			err := caller.RequireOperatorOrTrustedSystemServiceFromContext(connecttest.Context(t, tt.h))

			// Assert
			if tt.want == 0 {
				if err != nil {
					t.Errorf("err = %v, want admitted", err)
				}
				return
			}
			requireCode(t, err, tt.want)
		})
	}
}

func TestFromToken_carriesTheVerifiedClientID(t *testing.T) {
	// Arrange
	v := &fakeVerifier{identity: tokenverify.Identity{
		Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: "u-1"},
		ClientID:  "cli",
	}}

	// Act
	c, err := caller.FromToken(v, "tok")

	// Assert
	if err != nil {
		t.Fatalf("FromToken: %v", err)
	}
	if c.ClientID != "cli" {
		t.Errorf("ClientID = %q, want %q", c.ClientID, "cli")
	}
}
