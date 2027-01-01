package clusters_test

import (
	"strings"
	"testing"
)

// The Platform kubeconfig points at a closed port: the command prints what it saw, fails, and
// records nothing.
func TestClustersVerify_PrintsTheReportAndRecordsNothing(t *testing.T) {
	admin := registeredW3()
	f, stdout := newTestFactory(t, admin)

	err := execCommand(t, f, stdout, "clusters", "verify", "-f", existingClusterConfig(t), "--wait", "1s")

	if err == nil || !strings.Contains(err.Error(), "platform.recognition") {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{"CHECK", "registration", "PASS", "platform.recognition", "FAIL", "identity.trust",
		"end-to-end", "SKIP"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, stdout.String())
		}
	}
	if admin.gotClusterVerification != nil || admin.gotClusterState != nil {
		t.Error("the Platform was changed")
	}
}

func TestClustersVerify_NeedsTheFile(t *testing.T) {
	f, stdout := newTestFactory(t, &fakeAdmin{})

	if err := execCommand(t, f, stdout, "clusters", "verify"); err == nil {
		t.Error("want an error without --file")
	}
}
