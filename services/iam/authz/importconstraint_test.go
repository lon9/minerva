package authz_test

import (
	"os/exec"
	"strings"
	"testing"
)

// TestCheckPermissionHotPathDoesNotDependOnAuditLog enforces
// audit-log-design.md 1.1節/45行目: CheckPermission and ListEffectivePermissions
// are hot-path reads evaluated on every authorization decision and are
// explicitly out of audit scope (per-request volume, no audit value, and the
// design doc's 86行目 rationale that audit recording must not depend on IAM
// Authz's availability). Both implementations of CheckPermission — the
// in-process core in services/iam/authz and the gRPC-served copy in
// services/iam/nodeagent — must never import pkg/auditlog, so a future change
// cannot silently wire per-request audit recording into this path.
func TestCheckPermissionHotPathDoesNotDependOnAuditLog(t *testing.T) {
	// Arrange
	const forbidden = "github.com/lon9/minerva/pkg/auditlog"
	packages := []string{
		"github.com/lon9/minerva/services/iam/authz",
		"github.com/lon9/minerva/services/iam/nodeagent",
	}

	// Act & Assert
	for _, pkg := range packages {
		out, err := exec.Command("go", "list", "-deps", pkg).CombinedOutput()
		if err != nil {
			t.Fatalf("go list -deps %s: %v\n%s", pkg, err, out)
		}
		for dep := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
			if dep == forbidden {
				t.Errorf("%s must not depend on %s (audit-log-design.md 1.1節: CheckPermission is a hot path, out of audit scope)", pkg, forbidden)
			}
		}
	}
}
