package devcluster

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const sdkLanguageSuiteTimeout = 15 * time.Minute

// The TypeScript and Python SDKs (ADR-0152) have no Go test harness, so their Kind suites run here as
// subprocesses: the same Gateway, IAM and Function path the Go SDK tests use, reached through each
// language's own client. Each suite is opt-in (MINERVA_SDK_IT=1) and signs in with the saved
// refresh_token of the Kind profile, so the e2e only sets the switch and checks the exit status.

func runSDKLanguageSuite(t *testing.T, tool, dir string, args ...string) {
	t.Helper()
	if _, err := exec.LookPath(tool); err != nil {
		t.Skipf("%s is not installed", tool)
	}
	connectCluster(t) // skips without a dev cluster (CI), as the other Kind tests do
	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), sdkLanguageSuiteTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Dir = filepath.Join(root, dir)
	cmd.Env = append(os.Environ(), "MINERVA_SDK_IT=1")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s suite failed:\n%s", dir, out)
}

func TestSDKTypeScriptOnKindStack_UserAndWorkloadIdentityPathsPass(t *testing.T) {
	runSDKLanguageSuite(t, "npx", "sdk/typescript", "vitest", "run", "src/integration")
}

func TestSDKPythonOnKindStack_UserAndWorkloadIdentityPathsPass(t *testing.T) {
	runSDKLanguageSuite(t, "uv", "sdk/python", "run", "pytest", "tests/integration", "-q")
}
