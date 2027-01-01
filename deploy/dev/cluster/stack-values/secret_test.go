package stackvalues

// Invariants of the Secret Service release (secret-admin, ADR-0153). Same role as ai_test.go:
// the cross-chart wiring that a rendering test cannot see.

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestSecretReleaseIsInstalledAfterWhatItNeeds(t *testing.T) {
	r, _ := execRelease(t, "secret-admin")
	if r.chart != "secret-admin" || r.namespace != "secret" {
		t.Errorf("secret-admin: chart %q namespace %q, want chart secret-admin namespace secret", r.chart, r.namespace)
	}
	pos := map[string]int{}
	for i, r := range loadReleases(t) {
		pos[r.name] = i
	}
	for _, p := range [][2]string{
		{"postgres", "secret-admin"},
		{"hydra", "secret-admin"},
		{"traefik", "secret-admin"},
		{"audit-writer", "secret-admin"},
		{"secret-admin", "web-console"},
	} {
		a, okA := pos[p[0]]
		b, okB := pos[p[1]]
		if !okA || !okB || a >= b {
			t.Errorf("%s must be installed before %s", p[0], p[1])
		}
	}
}

func TestSecretHasItsOwnDatabaseMasterKeyAndTrustedServiceAccount(t *testing.T) {
	_, v := execRelease(t, "secret-admin")
	if got := lookup(v, "database.urlSecretRef.name"); got != "secret-database" {
		t.Errorf("database.urlSecretRef.name = %q, want secret-database", got)
	}
	if got := lookup(v, "audit.sourceService"); got != "secret" {
		t.Errorf("audit.sourceService = %q, want secret (audit-writer compares it with the registered service_name)", got)
	}
	read := func(path string) string {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	stack := read(stackScript)
	for _, want := range []string{
		"ensure_basic_auth postgres postgres-secret secret pg-secret",
		`ensure_secret secret secret-database "url=$(pg_dsn secret)"`,
		`ensure_secret secret secret-admin-master-key "key=$(master_key secret-admin)"`,
		`"secret-admin secret secret migrationJob"`,
	} {
		if !strings.Contains(stack, want) {
			t.Errorf("stack.sh lacks %s", want)
		}
	}
	bootstrap := read("../bootstrap.sh")
	for _, want := range []string{
		"secret-admin:secret:secret-admin-hydra-client",
		"--service-name=secret ",
		`--operator-endpoint="secret-$OPERATOR_HOST_SUFFIX"`,
	} {
		if !strings.Contains(bootstrap, want) {
			t.Errorf("bootstrap.sh lacks %s", want)
		}
	}
	if !regexp.MustCompile(`(?m)^for svc in .*\bsecret\b.*; do$`).MatchString(bootstrap) {
		t.Error("bootstrap.sh does not init the secret catalog")
	}
	if !regexp.MustCompile(`(?m)^IMAGE_SERVICES :=.*\bsecret-admin\b`).MatchString(read("../../../../mk/image.mk")) {
		t.Error("mk/image.mk IMAGE_SERVICES does not include secret-admin")
	}
}

func TestSecretNamespaceIsAdmittedByPostgres(t *testing.T) {
	_, v := execRelease(t, "postgres")
	list, _ := lookupAny(v, "networkPolicy.clientFrom").([]any)
	for _, e := range list {
		if strings.Contains(fmt.Sprint(e), "name:secret]") || strings.Contains(fmt.Sprint(e), "name:secret}") {
			return
		}
	}
	t.Error("postgres networkPolicy.clientFrom does not admit the secret namespace")
}

func TestConfigReadsSecretRefsThroughTheInternalEntryPoint(t *testing.T) {
	_, v := execRelease(t, "config-admin")
	if got := lookup(v, "config.secretPlatformAddr"); got != "traefik-internal.traefik.svc.cluster.local:8001" {
		t.Errorf("config.secretPlatformAddr = %q, want Traefik's internal entryPoint (never secret-admin directly)", got)
	}
}
