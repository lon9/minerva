package e2e

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestBuildCLI_LdflagsVersionInjection verifies the exact mechanism
// scripts/build-cli.sh (docs/todo/cli-sdk-implementation-todo.md Phase 6) relies
// on: `-ldflags "-X main.version=..."` overriding cli/cmd/minerva's
// `version` var, so a cross-compiled release binary reports the real
// version rather than the "dev" zero-value.
func TestBuildCLI_LdflagsVersionInjection(t *testing.T) {
	// Arrange
	binPath := filepath.Join(t.TempDir(), "minerva")
	buildCmd := exec.Command("go", "build", "-ldflags", "-X main.version=v1.2.3-test", "-o", binPath, "./cli/cmd/minerva")
	buildCmd.Dir = ".."
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	// Act
	out, err := exec.Command(binPath, "version").CombinedOutput()

	// Assert
	if err != nil {
		t.Fatalf("run `minerva version`: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "v1.2.3-test" {
		t.Fatalf("minerva version = %q, want %q", got, "v1.2.3-test")
	}
}

// TestBuildOperatorCLI_LdflagsVersionInjection is
// TestBuildCLI_LdflagsVersionInjection's counterpart for
// cli-operator/cmd/minerva-operator (docs/todo/operator-cli-sdk-implementation-todo.md
// Phase 6): scripts/build-cli.sh cross-compiles both binaries with the same
// -ldflags mechanism.
func TestBuildOperatorCLI_LdflagsVersionInjection(t *testing.T) {
	// Arrange
	binPath := filepath.Join(t.TempDir(), "minerva-operator")
	buildCmd := exec.Command("go", "build", "-ldflags", "-X main.version=v1.2.3-test", "-o", binPath, "./cli-operator/cmd/minerva-operator")
	buildCmd.Dir = ".."
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	// Act
	out, err := exec.Command(binPath, "version").CombinedOutput()

	// Assert
	if err != nil {
		t.Fatalf("run `minerva-operator version`: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "v1.2.3-test" {
		t.Fatalf("minerva-operator version = %q, want %q", got, "v1.2.3-test")
	}
}
