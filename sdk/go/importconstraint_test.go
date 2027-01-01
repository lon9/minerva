package paas_test

import (
	"os/exec"
	"strings"
	"testing"
)

// TestSDKDoesNotImportServerInternals enforces docs/design/cli-sdk-design.md 2 章:
// everything under sdk/go must depend only on the generated proto stubs
// (proto/paas/**/*.pb.go), never on services/... or pkg/..., so that sdk/go
// can later be split into its own Go module without rewriting imports.
func TestSDKDoesNotImportServerInternals(t *testing.T) {
	// Arrange
	forbiddenPrefixes := []string{
		"github.com/lon9/minerva/services/",
		"github.com/lon9/minerva/pkg/",
	}

	// Act
	out, err := exec.Command("go", "list", "-deps", "./...").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps ./...: %v\n%s", err, out)
	}

	// Assert
	for dep := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		for _, forbidden := range forbiddenPrefixes {
			if strings.HasPrefix(dep, forbidden) {
				t.Errorf("sdk/go must not depend on server internals (design doc 2 章), but found import of %q", dep)
			}
		}
	}
}
