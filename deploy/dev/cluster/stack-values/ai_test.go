package stackvalues

// Invariants of the AI Service release (ai-admin; docs/todo/ai-service-implementation-todo.md,
// Phase 8). Same role as metering_test.go: the cross-chart wiring that a rendering test
// cannot see.

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestAIReleaseIsListedInItsNamespace(t *testing.T) {
	r, _ := execRelease(t, "ai-admin")
	if r.chart != "ai-admin" || r.namespace != "ai" {
		t.Errorf("ai-admin: chart %q namespace %q, want chart ai-admin namespace ai", r.chart, r.namespace)
	}
}

func TestAIInstallOrder(t *testing.T) {
	pos := map[string]int{}
	for i, r := range loadReleases(t) {
		pos[r.name] = i
	}
	for _, p := range [][2]string{
		{"postgres", "ai-admin"},
		{"hydra", "ai-admin"},
		{"traefik", "ai-admin"},
		{"project-admin", "ai-admin"},
		{"organization-admin", "ai-admin"},
		{"audit-writer", "ai-admin"},
		{"ai-admin", "web-console"},
	} {
		a, okA := pos[p[0]]
		b, okB := pos[p[1]]
		if !okA || !okB {
			t.Errorf("order %s -> %s: a release is missing from %s", p[0], p[1], manifestFile)
			continue
		}
		if a >= b {
			t.Errorf("%s must be installed before %s", p[0], p[1])
		}
	}
}

func TestAIReadsItsOwnDatabaseSecretAndMasterKey(t *testing.T) {
	_, v := execRelease(t, "ai-admin")
	if got := lookup(v, "database.urlSecretRef.name"); got != "ai-database" {
		t.Errorf("database.urlSecretRef.name = %q, want ai-database", got)
	}
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	if !strings.Contains(script, `ensure_secret ai ai-database "url=$(pg_dsn ai)"`) {
		t.Error("stack.sh does not create ai/ai-database from the generated ai role")
	}
	if !strings.Contains(script, "ensure_basic_auth postgres postgres-ai ai pg-ai") {
		t.Error("stack.sh does not create the postgres-ai login Secret the postgres chart reads")
	}
	if !strings.Contains(script, `ensure_secret ai ai-admin-master-key "key=$(master_key ai-admin)"`) {
		t.Error("stack.sh does not create ai/ai-admin-master-key")
	}
	if ref := fmt.Sprint(lookupAny(v, "secretEncryptionKeyRef")); !strings.HasPrefix(ref, "k1=env:") {
		t.Errorf("secretEncryptionKeyRef = %q, want k1=env:NAME (no key material in values)", ref)
	}
}

func TestAIHydraClientIsRegisteredAsTheAIService(t *testing.T) {
	_, v := execRelease(t, "ai-admin")
	name := lookup(v, "hydra.clientSecretRef.name")
	raw, err := os.ReadFile("../bootstrap.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	if name == "" || !strings.Contains(script, "ai-admin:ai:"+name) {
		t.Errorf("bootstrap.sh does not write the Secret ai/%s for ai-admin", name)
	}
	if !strings.Contains(script, "--service-name=ai ") || !strings.Contains(script, `--operator-endpoint="ai-$OPERATOR_HOST_SUFFIX"`) {
		t.Error("bootstrap.sh does not register the trusted system service `ai` with its operator endpoint")
	}
	if !regexp.MustCompile(`for svc in [^;\n]*\bai\b`).MatchString(script) {
		t.Error("bootstrap.sh does not pull ai's permission catalog into IAM")
	}
	if got := lookup(v, "audit.sourceService"); got != "ai" {
		t.Errorf("audit.sourceService = %q, want ai (audit-writer compares it with the registered service_name)", got)
	}
}

func TestAINamespaceIsAdmittedByPostgresAndTraefik(t *testing.T) {
	for _, c := range []struct{ release, key string }{
		{"postgres", "networkPolicy.clientFrom"},
		{"traefik", "networkPolicy.internalFrom"},
	} {
		_, v := execRelease(t, c.release)
		list, _ := lookupAny(v, c.key).([]any)
		found := false
		for _, e := range list {
			if strings.Contains(fmt.Sprint(e), "name:ai]") || strings.Contains(fmt.Sprint(e), "name:ai}") {
				found = true
			}
		}
		if !found {
			t.Errorf("%s %s does not admit the ai namespace", c.release, c.key)
		}
	}
}

func TestAIImageIsBuilt(t *testing.T) {
	raw, err := os.ReadFile("../../../../mk/image.mk")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^IMAGE_SERVICES :=.*\bai-admin\b`).Match(raw) {
		t.Error("mk/image.mk IMAGE_SERVICES does not include ai-admin")
	}
}
