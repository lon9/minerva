package stackvalues

// Tracing is opt-in on Kind (DEV_TRACING=1): Jaeger alone holds about 500MB. Off, neither
// release is installed and nothing exports spans, because an exporter without a Collector
// retries and logs errors forever. releases.tsv keeps both, since production is generated from it.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runStackLib sources stack.sh for its functions, with kubectl and helm replaced by stubs that
// print their arguments, and runs body.
func runStackLib(t *testing.T, tracing, body string) string {
	t.Helper()
	bin := t.TempDir()
	for _, tool := range []string{"kubectl", "helm"} {
		stub := "#!/bin/sh\necho \"" + tool + " $*\"\n"
		if err := os.WriteFile(filepath.Join(bin, tool), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("bash", "-c", `STACK_LIB_ONLY=1 . ./stack.sh && `+body)
	cmd.Dir = ".."
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"),
		"DEV_CLUSTER_STATE_DIR="+t.TempDir(), "DEV_CLUSTER_NAME=minerva-dev", "DEV_TRACING="+tracing)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", body, err, out)
	}
	return string(out)
}

func TestTracingReleasesAreInstalledOnlyWhenAskedFor(t *testing.T) {
	for _, name := range []string{"jaeger", "otel-collector"} {
		row := name + " " + name + " monitoring"
		if out := runStackLib(t, "", "releases"); strings.Contains(out, row) {
			t.Errorf("%s is installed without DEV_TRACING", name)
		}
		if out := runStackLib(t, "1", "releases"); !strings.Contains(out, row) {
			t.Errorf("%s is not installed with DEV_TRACING=1", name)
		}
	}
}

func TestExportersSendSpansOnlyWhenTracingIsOn(t *testing.T) {
	const endpoint = "otlpEndpoint=http://otel-collector.monitoring.svc.cluster.local:4317"
	const traefikOff = "traefik.tracing.otlp.enabled=false"

	service := "install_release config-admin config-admin config"
	if out := runStackLib(t, "", service); strings.Contains(out, endpoint) {
		t.Errorf("config-admin exports spans without DEV_TRACING:\n%s", out)
	}
	if out := runStackLib(t, "1", service); !strings.Contains(out, endpoint) {
		t.Errorf("config-admin exports no spans with DEV_TRACING=1:\n%s", out)
	}

	// The hooks talk to the cluster; only the helm arguments matter here.
	traefik := "unset -f pre_install_traefik post_install_traefik; install_release traefik traefik traefik"
	if out := runStackLib(t, "", traefik); !strings.Contains(out, traefikOff) {
		t.Errorf("traefik exports spans without DEV_TRACING:\n%s", out)
	}
	if out := runStackLib(t, "1", traefik); strings.Contains(out, traefikOff) {
		t.Errorf("traefik exports no spans with DEV_TRACING=1:\n%s", out)
	}
}

// An `up` without DEV_TRACING also removes what an earlier traced run installed.
func TestUpRemovesTheTracingReleasesWhenTracingIsOff(t *testing.T) {
	off := runStackLib(t, "", "remove_tracing")
	for _, name := range []string{"jaeger", "otel-collector"} {
		if !strings.Contains(off, "helm uninstall "+name+" --namespace monitoring") {
			t.Errorf("%s is not uninstalled when tracing is off:\n%s", name, off)
		}
	}
	if on := runStackLib(t, "1", "remove_tracing"); strings.Contains(on, "uninstall") {
		t.Errorf("tracing releases are uninstalled with DEV_TRACING=1:\n%s", on)
	}

	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	_, up, _ := strings.Cut(string(raw), "\nup() {")
	up, _, _ = strings.Cut(up, "\n}\n")
	install, remove := strings.Index(up, "install_release"), strings.Index(up, "remove_tracing")
	if remove < install || install < 0 {
		t.Error("up() must call remove_tracing after the releases stopped exporting")
	}
}
