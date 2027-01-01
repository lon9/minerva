package main

import (
	"bufio"
	"os"
	"strings"
	"testing"

	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

// TestEnvExample_JWTAudienceMatchesGatewayAudience guards against the
// .env.example template drifting from hydralogin.GatewayAudience, the
// single value Web Console/CLI request and Hydra grants (see
// docs/todo/iam-implementation-todo.md "JWT audience未要求ギャップ"). A mismatch
// here makes ForwardAuth reject every login in local dev with
// ErrTokenInvalidAudience, exactly the bug this constant was introduced to
// fix.
func TestEnvExample_JWTAudienceMatchesGatewayAudience(t *testing.T) {
	f, err := os.Open("../../.env.example")
	if err != nil {
		t.Fatalf("open .env.example: %v", err)
	}
	defer f.Close()

	const key = "IAM_AUTHZ_JWT_AUDIENCE="
	var value string
	found := false
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if after, ok := strings.CutPrefix(line, key); ok {
			value = after
			found = true
			break
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan .env.example: %v", err)
	}
	if !found {
		t.Fatal(".env.example has no IAM_AUTHZ_JWT_AUDIENCE line")
	}

	if value != hydralogin.GatewayAudience {
		t.Errorf("IAM_AUTHZ_JWT_AUDIENCE = %q, want %q (hydralogin.GatewayAudience)", value, hydralogin.GatewayAudience)
	}
}
