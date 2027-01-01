package stackvalues

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// KV Service (ADR-0154) on the Kind stack: kv-admin needs workload-rbac and project-admin before
// it serves, and the Orchestrator's KVStoreReconciler is on.
func TestKVAdminIsListedInItsNamespaceAfterItsDependencies(t *testing.T) {
	pos := map[string]int{}
	have := map[string]release{}
	for i, r := range loadReleases(t) {
		pos[r.name] = i
		have[r.name] = r
	}
	r, ok := have["kv-admin"]
	if !ok {
		t.Fatalf("kv-admin is not in %s", manifestFile)
	}
	if r.chart != "kv-admin" || r.namespace != "kv" {
		t.Errorf("kv-admin: chart %q namespace %q, want kv-admin / kv", r.chart, r.namespace)
	}
	for _, dep := range []string{"workload-rbac", "project-admin", "orchestrator"} {
		if pos[dep] >= pos["kv-admin"] {
			t.Errorf("%s must be installed before kv-admin", dep)
		}
	}
}

func TestKVAdminHydraClientHasAPlaceholderSecretAndTheOrchestratorHasKVOn(t *testing.T) {
	_, admin := execRelease(t, "kv-admin")
	_, orch := execRelease(t, "orchestrator")
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	name := lookup(admin, "hydra.clientSecretRef.name")
	if !strings.Contains(string(raw), "ensure_secret_if_absent kv "+name+" ") {
		t.Errorf("stack.sh must create the placeholder Secret kv/%s with ensure_secret_if_absent", name)
	}
	if got := lookup(admin, "audit.sourceService"); got != "kv" {
		t.Errorf("audit.sourceService = %q, want kv (the registered service_name)", got)
	}
	if got := fmt.Sprint(lookupAny(orch, "kv.enabled")); got != "true" {
		t.Errorf("orchestrator kv.enabled = %q, want true", got)
	}
	if got := lookup(orch, "config.secretReaders.kv-admin.namespace"); got != "kv" {
		t.Errorf("orchestrator secretReaders.kv-admin.namespace = %q, want kv", got)
	}
}
