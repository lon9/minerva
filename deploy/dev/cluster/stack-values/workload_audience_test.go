package stackvalues

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ADR-0147: each workload cluster trusts an audience of its own, and each kubeconfig reads the
// token of that audience (the path the charts mount, deploy/helm/internal/tokenassert).

func TestKubeClustersOverlayGivesEachWorkloadClusterItsOwnToken(t *testing.T) {
	// Arrange: the Kind clusters are not reached; the Secret's contents are printed.
	readClusterFile(t, "kube-clusters.sh") // so the test cache tracks the sourced script
	overlays := t.TempDir()
	script := `set -euo pipefail
. ../kube-clusters.sh
kubectl() { echo Q0E=; }
ensure_namespace() { :; }
ensure_secret() {
  local arg
  shift 2
  for arg in "$@"; do
    echo "${arg%%=*} $(printf '%s\n' "${arg#*=}" | sed -n 's/^ *tokenFile: //p')"
  done
}
write_kube_clusters_overlays`
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = append(os.Environ(), "STATE_DIR=/nonexistent", "VALUES=.", "OVERLAYS="+overlays,
		"DEV_WORKLOAD_CLUSTERS=minerva-dev-wl2 minerva-dev-wl3")

	// Act
	out, err := cmd.CombinedOutput()

	// Assert
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{
		"default.kubeconfig /var/run/secrets/kubernetes.io/serviceaccount/token",
		"wl2.kubeconfig /var/run/secrets/minerva-workload/wl2/token",
		"wl3.kubeconfig /var/run/secrets/minerva-workload/wl3/token",
	} {
		if !strings.Contains(string(out), want+"\n") {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	overlay, err := os.ReadFile(filepath.Join(overlays, "application-admin", "kube-clusters.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(overlay), "tokenAudiencePrefix: minerva-workload-api\n") {
		t.Errorf("overlay sets no audience prefix:\n%s", overlay)
	}
}

func TestOIDCTrustGivesAWorkloadClusterOnlyItsOwnAudience(t *testing.T) {
	// Arrange: docker and kubectl are fakes; the node's new AuthenticationConfiguration is captured.
	readClusterFile(t, "oidc-trust.sh")
	readClusterFile(t, "kube-clusters.sh")
	bin, state := t.TempDir(), t.TempDir()
	written := filepath.Join(state, "auth.yaml")
	fake := func(name, body string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	fake("docker", `case "$*" in
  *"cat > "*) cat > "$WRITTEN" ;;
  *"grep -c"*) echo 1 ;;
esac
`)
	fake("kubectl", `case "$*" in
  *openid-configuration*) echo '{"issuer":"https://platform.test"}' ;;
esac
`)
	cmd := exec.Command("bash", "../oidc-trust.sh", "minerva-dev-wl3")
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"WRITTEN="+written, "DEV_CLUSTER_STATE_DIR="+state)

	// Act
	out, err := cmd.CombinedOutput()

	// Assert
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	config, err := os.ReadFile(written)
	if err != nil {
		t.Fatalf("nothing was written to the node: %v\n%s", err, out)
	}
	if !strings.Contains(string(config), "    audiences:\n    - minerva-workload-api-wl3\n  claimMappings:") {
		t.Errorf("wl3 must trust only minerva-workload-api-wl3:\n%s", config)
	}
}
