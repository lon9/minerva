package stackvalues

import (
	"os/exec"
	"strings"
	"testing"
)

const redeployScript = "../redeploy.sh"

// redeployPlan runs `redeploy.sh --dry-run args...`, which prints the commands it
// would run and needs neither a cluster nor Docker.
func redeployPlan(t *testing.T, args ...string) (string, error) {
	t.Helper()
	out, err := exec.Command("bash", append([]string{redeployScript, "--dry-run"}, args...)...).CombinedOutput()
	return string(out), err
}

func TestRedeployPlansBuildLoadAndRestartForOneImageRelease(t *testing.T) {
	// Arrange / Act
	out, err := redeployPlan(t, "iam-admin")
	// Assert
	if err != nil {
		t.Fatalf("redeploy.sh --dry-run iam-admin: %v\n%s", err, out)
	}
	for _, want := range []string{
		"make image-iam-admin",
		"kind load docker-image ghcr.io/minerva/iam-admin:0.1.0 --name minerva-dev",
		"-n iam rollout restart",
		"-n iam rollout status",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("plan lacks %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "make image-iam-admin") > strings.Index(out, "rollout restart") {
		t.Errorf("the image must be built before the Pods restart:\n%s", out)
	}
}

func TestRedeployBuildsEveryImageOfAMultiImageRelease(t *testing.T) {
	out, err := redeployPlan(t, "function")
	if err != nil {
		t.Fatalf("redeploy.sh --dry-run function: %v\n%s", err, out)
	}
	for _, want := range []string{"make image-function-admin", "make image-function-trigger-dispatcher"} {
		if !strings.Contains(out, want) {
			t.Errorf("plan lacks %q:\n%s", want, out)
		}
	}
}

func TestRedeployIncludesFunctionInvokerForOrchestrator(t *testing.T) {
	out, err := redeployPlan(t, "orchestrator")
	if err != nil {
		t.Fatalf("redeploy.sh --dry-run orchestrator: %v\n%s", err, out)
	}
	for _, want := range []string{"make image-orchestrator", "make image-function-invoker"} {
		if !strings.Contains(out, want) {
			t.Errorf("plan lacks %q:\n%s", want, out)
		}
	}
}

func TestRedeployBuildsWebConsoleWithItsOwnTarget(t *testing.T) {
	out, err := redeployPlan(t, "web-console")
	if err != nil {
		t.Fatalf("redeploy.sh --dry-run web-console: %v\n%s", err, out)
	}
	if !strings.Contains(out, "make image-web-console") || !strings.Contains(out, "-n web rollout restart") {
		t.Errorf("unexpected plan:\n%s", out)
	}
}

func TestRedeployRejectsUnknownRelease(t *testing.T) {
	out, err := redeployPlan(t, "no-such-release")
	if err == nil {
		t.Fatalf("want a failure for an unknown release, got:\n%s", out)
	}
	if !strings.Contains(out, "no-such-release") {
		t.Errorf("error should name the release:\n%s", out)
	}
}

func TestRedeployRejectsReleaseWithoutOwnImage(t *testing.T) {
	out, err := redeployPlan(t, "postgres")
	if err == nil {
		t.Fatalf("want a failure for a release that ships no minerva image, got:\n%s", out)
	}
	if !strings.Contains(out, "stack.sh up") {
		t.Errorf("error should point at stack.sh up:\n%s", out)
	}
}

func TestRedeployRequiresARelease(t *testing.T) {
	if out, err := redeployPlan(t); err == nil {
		t.Fatalf("want a usage failure without arguments, got:\n%s", out)
	}
}
