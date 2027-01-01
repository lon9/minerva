package caller

import (
	"fmt"
	"net/http"

	"github.com/lon9/minerva/pkg/connecterr"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/mcpaccess"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/tokenverify"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// SubjectAuthorizationHeader carries the end user's "Bearer <token>" on a call
// one service makes to another on that user's behalf (ADR-0156). Authorization
// keeps naming the calling service.
const SubjectAuthorizationHeader = "Minerva-Subject-Authorization"

// SubjectHeaders verifies the forwarded end user's token in h and returns the
// principal headers ForwardAuth would have set for that user, so the callee can
// run its ordinary permission check and audit as them. origin is the procedure
// the user called on the forwarding service: an MCP client's token must be
// allowed to call it (ADR-0034).
func SubjectHeaders(v IdentityVerifier, origin string, h Headers) (http.Header, error) {
	token, ok := tokenverify.BearerToken(h.Get(SubjectAuthorizationHeader))
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "caller: missing or malformed subject token")
	}
	identity, err := v.VerifyIdentity(token)
	if err != nil {
		return nil, connecterr.Cause(connect.CodeUnauthenticated, fmt.Errorf("caller: verify subject token: %w", err))
	}
	if identity.MCP && !mcpaccess.Allows(origin, identity.Scopes) {
		return nil, connect.NewError(connect.CodePermissionDenied, "caller: the MCP token's scope does not allow this call")
	}
	out := http.Header{}
	switch identity.Principal.Type {
	case rbac.PrincipalUser:
		out.Set(forwardauth.HeaderPrincipalType, "user")
	case rbac.PrincipalServiceAccount:
		out.Set(forwardauth.HeaderPrincipalType, "service_account")
	default:
		return nil, connect.NewError(connect.CodeUnauthenticated, "caller: unrecognized subject principal type")
	}
	out.Set(forwardauth.HeaderPrincipalID, identity.Principal.ID)
	if identity.ClientID != "" {
		out.Set(forwardauth.HeaderPrincipalClientID, identity.ClientID)
	}
	return out, nil
}
