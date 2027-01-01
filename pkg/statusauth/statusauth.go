// Package statusauth builds the token verifier the status listeners of the
// admin services use to re-verify ForwardAuth's headers (ADR-0141 Decision 3,
// IMP-69; see caller.ReverifyInterceptor).
package statusauth

import (
	"context"
	"fmt"
	"strings"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/tokenverify"
)

// FromEnv builds the verifier from <prefix>_JWKS_URL, <prefix>_JWT_ISSUER and
// <prefix>_JWT_AUDIENCE (the trio every Bearer-verifying service takes;
// the audience is the gateway audience, hydralogin.GatewayAudience). All
// three are required: a status listener must never start without the check,
// so a missing one fails the process at startup, naming every absent
// variable. getenv is os.Getenv in a binary.
func FromEnv(ctx context.Context, prefix string, getenv func(string) string) (caller.IdentityVerifier, error) {
	names := map[string]string{
		"JWKS_URL":     "",
		"JWT_ISSUER":   "",
		"JWT_AUDIENCE": "",
	}
	var missing []string
	for _, suffix := range []string{"JWKS_URL", "JWT_ISSUER", "JWT_AUDIENCE"} {
		name := prefix + "_" + suffix
		names[suffix] = getenv(name)
		if names[suffix] == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("%s: missing required env vars to re-verify the caller's token: %s", strings.ToLower(strings.ReplaceAll(prefix, "_", "-")), strings.Join(missing, ", "))
	}
	v, err := tokenverify.NewJWKSVerifier(ctx, names["JWKS_URL"], names["JWT_ISSUER"], names["JWT_AUDIENCE"])
	if err != nil {
		return nil, fmt.Errorf("build status listener token verifier: %w", err)
	}
	// MCP clients' tokens are accepted: caller.ReverifyInterceptor, the only user
	// of this verifier, limits them to their scope (ADR-0034).
	return v.AcceptingMCP(), nil
}
