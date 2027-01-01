package caller_test

import (
	"errors"
	"net/http"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/tokenverify"
	"github.com/lon9/minerva/proto/paas/config/v1/configv1connect"
)

type subjectVerifier struct {
	identity tokenverify.Identity
	err      error
}

func (v subjectVerifier) VerifyIdentity(string) (tokenverify.Identity, error) {
	return v.identity, v.err
}

const origin = configv1connect.ConfigServiceCreateConfigRevisionProcedure

func forwarded() http.Header {
	h := http.Header{}
	h.Set(caller.SubjectAuthorizationHeader, "Bearer subject-token")
	return h
}

func TestSubjectHeaders_DescribesTheVerifiedPrincipal(t *testing.T) {
	v := subjectVerifier{identity: tokenverify.Identity{
		Principal: rbac.Principal{ID: "user-1", Type: rbac.PrincipalUser}, ClientID: "minerva-mcp",
		MCP: true, Scopes: []string{"mcp:read", "mcp:write"},
	}}

	h, err := caller.SubjectHeaders(v, origin, forwarded())

	require.NoError(t, err)
	got, err := caller.FromHeaders(h)
	require.NoError(t, err)
	require.Equal(t, "user-1", got.Principal.ID)
	require.Equal(t, rbac.PrincipalUser, got.Principal.Type)
	require.Equal(t, "minerva-mcp", got.ClientID)
}

func TestSubjectHeaders_Refuses(t *testing.T) {
	user := tokenverify.Identity{Principal: rbac.Principal{ID: "user-1", Type: rbac.PrincipalUser}}
	readOnly := user
	readOnly.MCP, readOnly.Scopes = true, []string{"mcp:read"}

	cases := map[string]struct {
		v    subjectVerifier
		h    http.Header
		code connect.Code
	}{
		"no subject token":                 {subjectVerifier{identity: user}, http.Header{}, connect.CodeUnauthenticated},
		"a token that does not verify":     {subjectVerifier{err: errors.New("expired")}, forwarded(), connect.CodeUnauthenticated},
		"an MCP token without write scope": {subjectVerifier{identity: readOnly}, forwarded(), connect.CodePermissionDenied},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := caller.SubjectHeaders(tc.v, origin, tc.h)

			require.Equal(t, tc.code, connect.CodeOf(err))
		})
	}
}
