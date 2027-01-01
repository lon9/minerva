package stackvalues

// ADR-0131: a workload cluster's Traefik exports traces straight to the Platform's collector
// through the Traefik workload entryPoint's mutual-TLS OTLP route.

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestStackShCreatesTheOTLPClientSecretInAWorkloadCluster(t *testing.T) {
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	i := strings.Index(s, "ensure_otlp_client_secret()")
	if i < 0 {
		t.Fatal("stack.sh has no ensure_otlp_client_secret function")
	}
	fn := s[i:]
	if j := strings.Index(fn, "\n}\n"); j > 0 {
		fn = fn[:j]
	}
	for _, want := range []string{
		`workload-mtls.sh" client "$CLUSTER_ID"`, "otlp-client-tls",
		`ca.crt="$SECRETS_DIR/workload-mtls/server-ca.crt"`, `"$CLUSTER" != minerva-dev`,
	} {
		if !strings.Contains(fn, want) {
			t.Errorf("ensure_otlp_client_secret lacks %q:\n%s", want, fn)
		}
	}
	if strings.Contains(fn, ".key\" ") && strings.Contains(fn, "client-ca.key") {
		t.Error("a CA key must never reach a workload cluster")
	}
}

// The exporter has no server-name override, so the workload cluster's DNS must resolve the OTLP
// route's host to the Platform node (CoreDNS hosts block), or the dial fails before TLS.
func TestStackShResolvesTheOTLPHostInAWorkloadCluster(t *testing.T) {
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	i := strings.Index(s, "wire_platform_otlp_dns()")
	if i < 0 {
		t.Fatal("stack.sh has no wire_platform_otlp_dns function")
	}
	fn := s[i:]
	if j := strings.Index(fn, "\n}\n"); j > 0 {
		fn = fn[:j]
	}
	for _, want := range []string{"otlp.minerva.example", "coredns", "hosts", "minerva-dev-control-plane", `"$CLUSTER" != minerva-dev`} {
		if !strings.Contains(fn, want) {
			t.Errorf("wire_platform_otlp_dns lacks %q:\n%s", want, fn)
		}
	}
	w := s[strings.Index(s, "\nworkload() {"):]
	if !strings.Contains(w[:strings.Index(w, "\n}\n")], "wire_platform_otlp_dns") {
		t.Error("workload() must call wire_platform_otlp_dns")
	}
}

// A workload cluster's own Traefik (the apps edge) exports spans to the same Platform route as
// the controllers (ADR-0131). The shared traefik.yaml points at the in-cluster collector, which a
// workload-only cluster does not have, so the cluster's file replaces it: mutual TLS with the
// cluster certificate mounted from otlp-client-tls, and the cluster id as a resource attribute.
func TestWorkloadTraefikExportsTracesToThePlatformOTLPRoute(t *testing.T) {
	raw, err := os.ReadFile("clusters/wl2/traefik.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := yaml.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"traefik.tracing.otlp.grpc.endpoint":                    "otlp.minerva.example:30802",
		"traefik.tracing.otlp.grpc.tls.ca":                      "/etc/minerva/otlp-tls/ca.crt",
		"traefik.tracing.otlp.grpc.tls.cert":                    "/etc/minerva/otlp-tls/tls.crt",
		"traefik.tracing.otlp.grpc.tls.key":                     "/etc/minerva/otlp-tls/tls.key",
		"traefik.tracing.resourceAttributes.minerva.cluster.id": "",
	} {
		if path == "traefik.tracing.resourceAttributes.minerva.cluster.id" {
			continue // dotted key; checked below
		}
		if got := lookup(v, path); got != want {
			t.Errorf("clusters/wl2/traefik.yaml %s = %q, want %q", path, got, want)
		}
	}
	if insecure := lookupAny(v, "traefik.tracing.otlp.grpc.insecure"); insecure != false {
		t.Errorf("grpc.insecure = %v, want false (the route is mutual TLS)", insecure)
	}
	attrs, _ := lookupAny(v, "traefik.tracing.resourceAttributes").(map[string]any)
	if attrs["minerva.cluster.id"] != "wl2" {
		t.Errorf("resourceAttributes = %v, want minerva.cluster.id=wl2", attrs)
	}
	// Helm replaces lists, so the file must keep the chart's own mount next to the new one. The workload
	// mTLS Secrets are read by Traefik through its Kubernetes provider, not mounted (deploy/helm/traefik).
	vols, _ := lookupAny(v, "traefik.volumes").([]any)
	names := map[string]string{}
	for _, e := range vols {
		m, _ := e.(map[string]any)
		n, _ := m["name"].(string)
		p, _ := m["mountPath"].(string)
		names[n] = p
	}
	for n, p := range map[string]string{
		"minerva-traefik-dynamic": "/etc/traefik/dynamic",
		"otlp-client-tls":         "/etc/minerva/otlp-tls",
	} {
		if names[n] != p {
			t.Errorf("traefik.volumes[%s] mountPath = %q, want %q", n, names[n], p)
		}
	}
	for _, stale := range []string{"minerva-workload-mtls", "minerva-workload-client-ca"} {
		if _, ok := names[stale]; ok {
			t.Errorf("traefik.volumes still mounts %s: Traefik reads it through the Kubernetes provider, a mounted copy would be a second source that is never re-read", stale)
		}
	}
}

func TestStackShCreatesTheOTLPClientSecretForAWorkloadTraefik(t *testing.T) {
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	i := strings.Index(s, "pre_install_traefik()")
	if i < 0 {
		t.Fatal("stack.sh has no pre_install_traefik")
	}
	fn := s[i:]
	if j := strings.Index(fn, "\n}\n"); j > 0 {
		fn = fn[:j]
	}
	if !strings.Contains(fn, "ensure_otlp_client_secret traefik") {
		t.Error("pre_install_traefik must create otlp-client-tls in the traefik namespace (its values are nested, so the generic otlpEndpoint check does not fire)")
	}
}

// The dev stack reaches the workload entryPoint over plaintext NodePorts (30802 etc.); production
// terminates TLS there (deploy/helm/traefik values.yaml), so the shared dev values switch it off.
func TestDevTraefikKeepsTheWorkloadEntryPointPlaintext(t *testing.T) {
	raw, err := os.ReadFile("traefik.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Traefik struct {
			Ports struct {
				Workload struct {
					HTTP struct {
						TLS struct {
							Enabled *bool `yaml:"enabled"`
						} `yaml:"tls"`
					} `yaml:"http"`
				} `yaml:"workload"`
			} `yaml:"ports"`
		} `yaml:"traefik"`
	}
	if err := yaml.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if e := v.Traefik.Ports.Workload.HTTP.TLS.Enabled; e == nil || *e {
		t.Errorf("traefik.ports.workload.http.tls.enabled = %v, want false in the dev values", e)
	}
}
