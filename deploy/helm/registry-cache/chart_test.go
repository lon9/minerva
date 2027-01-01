// Package registrycachechart guards the workload cluster's pull-through cache zot
// (ADR-0151): bearer-only auth, sync onDemand against the upstream with a scheme-less
// credentials key, untagged manifests kept, a local PVC, and a policy that admits only the
// cluster's nodes.
package registrycachechart

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

var requiredSets = []string{
	"--set=image.repository=ghcr.io/project-zot/zot",
	"--set=image.tag=v2.1.24",
	"--set=upstream.host=registry.minerva.example",
	"--set=token.realm=https://registry.minerva.example/token",
	"--set=token.service=registry.minerva.example",
}

func render(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("helm", append([]string{"template", "registry-cache", "."}, append(requiredSets, args...)...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stderr.String(), err
	}
	return stdout.String(), nil
}

func zotConfig(t *testing.T, out string) map[string]any {
	t.Helper()
	for _, doc := range strings.Split(out, "\n---\n") {
		if !strings.Contains(doc, "kind: ConfigMap") {
			continue
		}
		_, body, _ := strings.Cut(doc, "config.json: |")
		var cfg map[string]any
		if err := json.Unmarshal([]byte(body), &cfg); err != nil {
			t.Fatalf("config.json is not JSON: %v\n%s", err, body)
		}
		return cfg
	}
	t.Fatal("no ConfigMap rendered")
	return nil
}

func TestConfigSyncsOnDemandWithSchemelessCredentialsAndKeepsDigestImages(t *testing.T) {
	out, err := render(t)
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	cfg := zotConfig(t, out)

	sync := cfg["extensions"].(map[string]any)["sync"].(map[string]any)
	reg := sync["registries"].([]any)[0].(map[string]any)
	if reg["onDemand"] != true || reg["urls"].([]any)[0] != "https://registry.minerva.example" {
		t.Errorf("sync registry = %v, want onDemand against the upstream", reg)
	}
	// zot refuses to start with maxRetries and no retryDelay (found on the Kind cluster).
	if reg["maxRetries"] != nil && reg["retryDelay"] == nil {
		t.Errorf("sync registry sets maxRetries without retryDelay: %v", reg)
	}
	if sync["credentialsFile"] != "/etc/zot/sync/sync-credentials.json" {
		t.Errorf("credentialsFile = %v", sync["credentialsFile"])
	}
	policy := cfg["storage"].(map[string]any)["retention"].(map[string]any)["policies"].([]any)[0].(map[string]any)
	if policy["deleteUntagged"] != false {
		t.Errorf("deleteUntagged = %v, must be false or digest-pulled images are garbage collected", policy["deleteUntagged"])
	}
	if _, ok := cfg["http"].(map[string]any)["accessControl"]; ok {
		t.Error("accessControl must be absent: the token's access claim decides")
	}
	if _, ok := cfg["http"].(map[string]any)["auth"].(map[string]any)["bearer"]; !ok {
		t.Error("bearer auth is missing")
	}
}

func TestRendersLocalClaimAndNodePortService(t *testing.T) {
	out, err := render(t)
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, want := range []string{"kind: PersistentVolumeClaim", "claimName: registry-cache-data", "type: NodePort", "nodePort: 30501", "type: Recreate", "secretName: \"registry-cache-sync-credentials\""} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered manifests lack %q", want)
		}
	}
	if strings.Contains(out, "kind: CiliumNetworkPolicy") {
		t.Error("the policy must be opt-in (networkPolicy.enabled)")
	}
}

// Under Cilium the other nodes of the cluster are the `remote-node` entity, which a
// NetworkPolicy ipBlock never matches (found on the Kind cluster: only the node running the
// cache could pull), so the policy is a CiliumNetworkPolicy on entities.
func TestPolicyAdmitsOnlyThisClustersNodes(t *testing.T) {
	out, err := render(t, "--set=networkPolicy.enabled=true")
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, want := range []string{"kind: CiliumNetworkPolicy", "fromEntities", "- host", "- remote-node", "- world"} {
		if !strings.Contains(out, want) {
			t.Errorf("policy lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "ipBlock") {
		t.Error("ipBlock does not match nodes under Cilium")
	}
}

func TestRejectsMissingOrSchemedValues(t *testing.T) {
	for _, tc := range [][]string{{"--set=image.tag="}, {"--set=upstream.host=https://registry.minerva.example"}} {
		if out, err := render(t, tc...); err == nil {
			t.Errorf("render with %v succeeded, want failure:\n%s", tc, out)
		}
	}
}

func TestUpstreamSchemeIsConfigurableAndValidated(t *testing.T) {
	out, err := render(t, "--set=upstream.scheme=http")
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	sync := zotConfig(t, out)["extensions"].(map[string]any)["sync"].(map[string]any)
	if got := sync["registries"].([]any)[0].(map[string]any)["urls"].([]any)[0]; got != "http://registry.minerva.example" {
		t.Errorf("sync url = %v, want the http upstream", got)
	}
	if out, err := render(t, "--set=upstream.scheme=ftp"); err == nil {
		t.Errorf("scheme ftp accepted:\n%s", out)
	}
}
