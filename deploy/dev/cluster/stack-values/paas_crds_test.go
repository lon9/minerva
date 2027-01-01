package stackvalues

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A CRD whose status.storedVersions still names a version the paas-crds chart dropped (v1alpha1 ->
// v1beta1) cannot be upgraded in place: the API server refuses, so a workload-only cluster that
// missed the rename stays on the old API and every Environment sits at AwaitingProvisioning.
// minerva is pre-release (no storage migration), so stack.sh recreates such a CRD when no object
// of it exists and refuses to touch it when one does.

type fakeCRDCluster struct {
	// stored is the CRD's status.storedVersions.
	stored string
	// objects is what `kubectl get <plural> -A --no-headers` prints.
	objects string
	// listFails makes that listing fail (API server unreachable).
	listFails bool
}

// runRecreateStaleCRDs runs stack.sh's recreate_stale_paas_crds against a fake kubectl that
// serves one CRD, environments.paas.dev, and logs every call. It returns the output, the exit
// error and the logged kubectl calls.
func runRecreateStaleCRDs(t *testing.T, c fakeCRDCluster) (string, string, error) {
	t.Helper()
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join(root, "deploy/dev/cluster/stack.sh"))
	if err != nil {
		t.Fatal(err)
	}
	fn := extractShellFunction(t, string(script), "recreate_stale_paas_crds")

	bin := t.TempDir()
	calls := filepath.Join(bin, "calls.log")
	listExit := "0"
	if c.listFails {
		listExit = "1"
	}
	fake := "#!/usr/bin/env bash\n" +
		"echo \"$*\" >>\"" + calls + "\"\n" +
		"case \"$*\" in\n" +
		"  'get crd -o name') echo customresourcedefinition.apiextensions.k8s.io/environments.paas.dev ;;\n" +
		"  'get customresourcedefinition.apiextensions.k8s.io/environments.paas.dev -o jsonpath={.status.storedVersions[*]}') printf '%s' '" + c.stored + "' ;;\n" +
		"  'get environments.paas.dev -A --no-headers') printf '%s' '" + c.objects + "'; exit " + listExit + " ;;\n" +
		"  delete*) ;;\n" +
		"  *) exit 1 ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(bin, "kubectl"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("bash", "-c", "set -euo pipefail\nROOT="+root+"\n"+fn+"\nrecreate_stale_paas_crds")
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, runErr := cmd.CombinedOutput()
	logged, _ := os.ReadFile(calls)
	return string(out), string(logged), runErr
}

// extractShellFunction returns the text of `name() { ... }` from script, up to the first line that
// is exactly "}".
func extractShellFunction(t *testing.T, script, name string) string {
	t.Helper()
	start := strings.Index(script, "\n"+name+"() {")
	if start < 0 {
		t.Fatalf("stack.sh defines no function %s", name)
	}
	rest := script[start+1:]
	end := strings.Index(rest, "\n}\n")
	if end < 0 {
		t.Fatalf("function %s has no closing brace", name)
	}
	return rest[:end+3]
}

func TestRecreateStaleCRDsDeletesACRDWhoseStoredVersionTheChartDropped(t *testing.T) {
	// Arrange
	cluster := fakeCRDCluster{stored: "v1alpha1"}

	// Act
	out, calls, err := runRecreateStaleCRDs(t, cluster)

	// Assert
	if err != nil {
		t.Fatalf("recreate_stale_paas_crds failed: %v\n%s", err, out)
	}
	if !strings.Contains(calls, "delete customresourcedefinition.apiextensions.k8s.io/environments.paas.dev") {
		t.Errorf("stale CRD was not deleted; kubectl calls:\n%s", calls)
	}
}

func TestRecreateStaleCRDsRefusesWhenObjectsStillExist(t *testing.T) {
	cluster := fakeCRDCluster{stored: "v1alpha1", objects: "env-1 5d"}

	out, calls, err := runRecreateStaleCRDs(t, cluster)

	if err == nil {
		t.Fatalf("succeeded although an Environment still exists:\n%s", out)
	}
	if strings.Contains(calls, "delete") {
		t.Errorf("deleted a CRD that still has objects; kubectl calls:\n%s", calls)
	}
	for _, want := range []string{"environments.paas.dev", "v1alpha1"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestRecreateStaleCRDsKeepsACRDWhoseStoredVersionIsCurrent(t *testing.T) {
	cluster := fakeCRDCluster{stored: "v1beta1"}

	out, calls, err := runRecreateStaleCRDs(t, cluster)

	if err != nil {
		t.Fatalf("recreate_stale_paas_crds failed: %v\n%s", err, out)
	}
	if strings.Contains(calls, "delete") {
		t.Errorf("deleted an up-to-date CRD; kubectl calls:\n%s", calls)
	}
}

func TestRecreateStaleCRDsKeepsTheCRDWhenObjectsCannotBeListed(t *testing.T) {
	// An unreachable API server must not read as "no objects".
	cluster := fakeCRDCluster{stored: "v1alpha1", listFails: true}

	out, calls, err := runRecreateStaleCRDs(t, cluster)

	if err == nil {
		t.Fatalf("succeeded although the objects could not be listed:\n%s", out)
	}
	if strings.Contains(calls, "delete") {
		t.Errorf("deleted a CRD whose objects could not be listed; kubectl calls:\n%s", calls)
	}
}
