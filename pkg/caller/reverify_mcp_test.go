package caller

import (
	"testing"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/tokenverify"
)

// A pod that reaches an internal listener directly skips ForwardAuth, so the
// scope of an MCP token is checked here too.
func TestReverify_limitsMCPTokens(t *testing.T) {
	const (
		read  = "/paas.project.v1.ProjectPlatformAdminService/ListClusters"
		write = "/paas.project.v1.ProjectService/CreateEnvironment"
	)
	token := func(scopes ...string) fakeVerifier {
		return fakeVerifier{identity: tokenverify.Identity{
			Principal: rbac.Principal{ID: "p-1", Type: rbac.PrincipalUser},
			MCP:       true,
			Scopes:    scopes,
		}}
	}
	cases := []struct {
		name      string
		verifier  fakeVerifier
		procedure string
		wantCode  connect.Code // 0 = admitted
	}{
		{"read scope reads", token("mcp:read"), read, 0},
		{"read scope cannot write", token("mcp:read"), write, connect.CodePermissionDenied},
		{"write scope writes", token("mcp:write"), write, 0},
		{"an RPC that is not a tool is refused", token("mcp:write"), "/paas.iam.v1.ServiceOperatorService/OnProjectDeleted", connect.CodePermissionDenied},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Reverify(tc.verifier, tc.procedure, withBearer(headers("user", nil)))

			if tc.wantCode == 0 {
				if err != nil {
					t.Fatalf("Reverify() = %v, want nil", err)
				}
				return
			}
			if got := connect.CodeOf(err); got != tc.wantCode {
				t.Fatalf("Reverify() code = %v (%v), want %v", got, err, tc.wantCode)
			}
		})
	}
}
