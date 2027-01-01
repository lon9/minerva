package wire_test

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The dedicated Storage and NATS clusters (ADR-0149, ADR-0150; data.sh). wire.sh switches the
// renderers with MC_STORAGE_ID / MC_NATS_ID and their addresses; unset, they keep the co-located
// layout, which the other tests of this package pin.

const dedicated = `MC_STORAGE_ID=storage MC_STORAGE_IP=203.0.113.5 MC_NATS_ID=nats MC_NATS_IP=203.0.113.6; `

func renderData(t *testing.T, call string) string {
	t.Helper()
	mustRead(t, "data.sh") // the test cache tracks only what this process opens
	return render(t, call)
}

func allDocs(t *testing.T, raw string) []map[string]any {
	t.Helper()
	var out []map[string]any
	dec := yaml.NewDecoder(strings.NewReader(raw))
	for {
		var m map[string]any
		if err := dec.Decode(&m); err != nil {
			break
		}
		if m != nil {
			out = append(out, m)
		}
	}
	return out
}

func writeFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// k3s names its cluster, user and context `default`: two kubeconfigs in one KUBECONFIG would merge
// into one, and scripts/pubsub-dev-nats would write the NATS cluster's Secret to the Platform.
func TestKubeconfigsAreNamedAfterTheirCluster(t *testing.T) {
	// Arrange
	file := writeFile(t, t.TempDir(), "k3s.yaml", `apiVersion: v1
clusters:
- cluster:
    certificate-authority-data: Q0E=
    server: https://api-nats.mc.example.com:6443
  name: default
contexts:
- context:
    cluster: default
    user: default
  name: default
current-context: default
kind: Config
preferences: {}
users:
- name: default
  user:
    client-certificate-data: Q0U=
`)

	// Act
	m := parse(t, renderData(t, `mc_rename_kubeconfig nats <`+file))

	// Assert
	cluster := m["clusters"].([]any)[0].(map[string]any)
	ctx := m["contexts"].([]any)[0].(map[string]any)
	inner := ctx["context"].(map[string]any)
	got := []any{cluster["name"], ctx["name"], inner["cluster"], inner["user"],
		m["users"].([]any)[0].(map[string]any)["name"], m["current-context"]}
	for i, v := range got {
		if v != "nats" {
			t.Errorf("name %d = %v, want nats (all: %v)", i, v, got)
		}
	}
	if cluster["cluster"].(map[string]any)["server"] != "https://api-nats.mc.example.com:6443" {
		t.Error("the server must be left as it is")
	}
}

// With the NATS cluster, the Platform no longer serves 4222 (the firewall closes it); tenants reach
// S3 on the Storage node's 443 and the Tenant NATS on the NATS node's 4222, nothing else of theirs.
func TestEgressLimitsGiveTheDataNodesOnlyTheirEntrances(t *testing.T) {
	// Act
	overlay := parse(t, renderData(t, dedicated+`MC_EGRESS_PORT_LIMITS=$(mc_egress_port_limits 203.0.113.1 203.0.113.2)
mc_workload_values orchestrator mc.example.com w1 amd64`))

	// Assert
	var got []string
	for _, l := range overlay["config"].(map[string]any)["egressPortLimits"].([]any) {
		m := l.(map[string]any)
		got = append(got, fmt.Sprint(m["cidr"], " ", m["ports"]))
	}
	want := []string{"203.0.113.1/32 [80 443]", "203.0.113.2/32 [80 443]", "203.0.113.5/32 [443]", "203.0.113.6/32 [4222]"}
	if !slices.Equal(got, want) {
		t.Errorf("config.egressPortLimits = %v, want %v", got, want)
	}
}

func TestIsolationValuesProbeTheDataNodesInsteadOfThePlatformsNATS(t *testing.T) {
	// Act
	raw := renderData(t, dedicated+isolationCall)

	// Assert
	var v isolationValues
	if err := yaml.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	names := map[string]bool{}
	for _, p := range v.Probes {
		got[fmt.Sprintf("%s:%d", p.Host, p.Port)] = p.Expect
		if names[p.Name] {
			t.Errorf("two probes are called %q", p.Name)
		}
		names[p.Name] = true
	}
	for target, want := range map[string]string{
		"nats.mc.example.com:4222": "open",
		"s3.mc.example.com:443":    "open",
		"203.0.113.1:4222":         "closed",
		"203.0.113.6:4222":         "open",
		"203.0.113.6:443":          "closed", // /federate, the Platform's only
		"203.0.113.6:6443":         "closed",
		"203.0.113.5:443":          "open",
		"203.0.113.5:6443":         "closed",
	} {
		if got[target] != want {
			t.Errorf("probe %s = %q, want %q", target, got[target], want)
		}
	}
}

// pubsub-admin and the trigger dispatchers reach the NATS cluster directly, so the Platform's Traefik
// keeps no tenantnats entryPoint (and no router for it).
func TestPlatformTraefikDropsTheTenantNATSEntryPointForTheNATSCluster(t *testing.T) {
	// Act
	hostPorts, _, out := renderTraefik(t, renderData(t, dedicated+`mc_platform_values traefik mc.example.com`))

	// Assert
	want := map[string]int{"web": 8000, "workload": 8002}
	if !maps.Equal(hostPorts, want) {
		t.Errorf("hostPorts = %v, want %v", hostPorts, want)
	}
	if strings.Contains(out, "tenantnats") {
		t.Error("a tenantnats entryPoint or router is still rendered")
	}
}

func TestPlatformLayerPointsS3AtTheStorageClusterAndFederatesBoth(t *testing.T) {
	// Arrange
	dir := t.TempDir()

	// Act
	renderData(t, dedicated+`mc_render_cluster platform `+dir+` mc.example.com amd64 w1=amd64=https://issuer`)

	// Assert
	global := parse(t, mustRead(t, filepath.Join(dir, "_global.yaml")))
	if s := global["global"].(map[string]any)["storage"].(map[string]any)["internalS3Endpoint"]; s != "https://s3.mc.example.com" {
		t.Errorf("internalS3Endpoint = %v", s)
	}
	prom := parse(t, mustRead(t, filepath.Join(dir, "prometheus.yaml")))
	assertDeclared(t, "prometheus", parse(t, mustRead(t, "../../../helm/prometheus/values.yaml")), prom)
	var targets []string
	for _, f := range prom["federations"].([]any) {
		m := f.(map[string]any)
		if m["scheme"] != "https" || len(m["match"].([]any)) == 0 {
			t.Errorf("federation %v: want https and a match", m)
		}
		targets = append(targets, fmt.Sprint(m["target"]))
	}
	if want := []string{"federate-storage.mc.example.com:443", "federate-nats.mc.example.com:443"}; !slices.Equal(targets, want) {
		t.Errorf("federation targets = %v, want %v", targets, want)
	}
	// The annotated-pods job labels each series with its Pod's `app`, so a selector on
	// job="annotated-pods" matches nothing: the series are chosen by name.
	var matches []string
	for _, f := range prom["federations"].([]any) {
		for _, m := range f.(map[string]any)["match"].([]any) {
			matches = append(matches, fmt.Sprint(m))
		}
	}
	want := []string{`{__name__=~"SeaweedFS_.*"}`, `{__name__="up"}`, `{__name__=~"gnatsd_.*|jetstream_.*"}`, `{__name__="up"}`}
	if !slices.Equal(matches, want) {
		t.Errorf("federation matches = %q, want %q", matches, want)
	}
}

func TestCoLocatedPlatformLayerWritesNoDataClusterFiles(t *testing.T) {
	// Arrange: a file left over from a separated run must go as well.
	dir := t.TempDir()
	writeFile(t, dir, "_global.yaml", "stale: true\n")

	// Act
	renderData(t, `mc_render_cluster platform `+dir+` mc.example.com amd64 w1=amd64=https://issuer`)

	// Assert
	for _, name := range []string{"_global.yaml", "prometheus.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s written for the co-located layout", name)
		}
	}
}

// The build logs go to the Storage cluster's publicly certified entrance, not the Platform's.
func TestWorkloadBuildLogsFollowTheStorageCluster(t *testing.T) {
	for prefix, want := range map[string]string{"": "https://s3.mc.example.com:8002", dedicated: "https://s3.mc.example.com"} {
		overlay := parse(t, renderData(t, prefix+`mc_workload_values build-controller mc.example.com w1 amd64`))
		if got := overlay["logArchive"].(map[string]any)["s3Endpoint"]; got != want {
			t.Errorf("logArchive.s3Endpoint = %v, want %v", got, want)
		}
	}
}

func TestDataClusterOverlaysSetOnlyKeysTheirChartsDeclare(t *testing.T) {
	for role, list := range map[string]string{"storage": "MC_STORAGE_OVERLAYS", "nats": "MC_NATS_OVERLAYS"} {
		for _, name := range strings.Fields(renderData(t, `echo "$`+list+`"`)) {
			// Arrange
			chart := parse(t, mustRead(t, filepath.Join("../../../helm", name, "values.yaml")))

			// Act
			overlay := parse(t, renderData(t, `mc_data_values `+name+` `+role+` `+role+` 203.0.113.1/32`))

			// Assert
			if len(overlay) == 0 {
				t.Errorf("%s/%s renders no overlay", role, name)
			}
			assertDeclared(t, name, chart, overlay)
			if name == "prometheus" && (overlay["clusterID"] != role || overlay["platformAlerts"].(map[string]any)["enabled"] != false) {
				t.Errorf("%s prometheus: clusterID %v, platformAlerts %v", role, overlay["clusterID"], overlay["platformAlerts"])
			}
		}
	}
}

// The real chart with the three layers it gets on the NATS cluster: the client port on the node, open
// to the named addresses only, no pubsub-admin peer, and the exporter for federation.
func TestNATSClusterTenantNATSTakesTheNodePortForTheNamedClientsOnly(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	shared := writeFile(t, dir, "shared.yaml",
		strings.ReplaceAll(mustRead(t, "../values/nats-tenant.yaml"), "__PLATFORM_DOMAIN__", "mc.example.com"))
	cluster := writeFile(t, dir, "cluster.yaml", renderData(t, `mc_data_values nats-tenant nats nats 203.0.113.1/32 10.0.0.11/32`))

	// Act
	out, err := exec.Command("helm", "template", "nats-tenant", "../../../helm/nats-tenant", "--namespace", "nats-tenant",
		"-f", "../../../dev/cluster/stack-values/nats-tenant.yaml", "-f", shared, "-f", cluster).CombinedOutput()

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	text := string(out)
	for _, want := range []string{"hostPort: 4222", "cidr: 203.0.113.1/32", "cidr: 10.0.0.11/32", "prometheus-nats-exporter:"} {
		if !strings.Contains(text, want) {
			t.Errorf("rendered chart lacks %q", want)
		}
	}
	for _, unwanted := range []string{"app: pubsub-admin", "kubernetes.io/metadata.name: traefik", "paas.dev/project-id", "172.16.0.0/12", "type: LoadBalancer"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("rendered chart still admits or sets %q", unwanted)
		}
	}
}

// Upstream Traefik on a data cluster: websecure on the node's 443 and nothing else on the node, no
// LoadBalancer Service (k3s runs without servicelb), routes across namespaces.
func TestDataClusterTraefikTakesOnlyTheNodes443(t *testing.T) {
	// Arrange
	file := writeFile(t, t.TempDir(), "traefik.yaml", renderData(t, `mc_data_traefik_values`))
	chart := "../../../helm/traefik/charts/traefik-43.4.0.tgz"
	if _, err := os.Stat(chart); err != nil {
		t.Skipf("upstream chart not vendored (helm dependency build deploy/helm/traefik): %v", err)
	}

	// Act
	out, err := exec.Command("helm", "template", "traefik", chart, "--namespace", "traefik", "-f", file).CombinedOutput()

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	var deployment traefikDeployment
	hostPorts := map[string]int{}
	for _, doc := range strings.Split(string(out), "\n---") {
		var obj traefikDeployment
		if yaml.Unmarshal([]byte(doc), &obj) != nil || obj.Kind != "Deployment" {
			continue
		}
		deployment = obj
		for _, p := range obj.Spec.Template.Spec.Containers[0].Ports {
			if p.HostPort != 0 {
				hostPorts[p.Name] = p.HostPort
			}
		}
	}
	if want := map[string]int{"websecure": 443}; !maps.Equal(hostPorts, want) {
		t.Errorf("hostPorts = %v, want %v", hostPorts, want)
	}
	assertReplacesInPlace(t, deployment)
	text := string(out)
	if strings.Contains(text, "type: LoadBalancer") || !strings.Contains(text, "--providers.kubernetescrd.allowCrossNamespace=true") {
		t.Errorf("want a ClusterIP Service and cross-namespace CRD routes:\n%s", text)
	}
}

func TestStorageEntranceRoutesS3ToWhereStorageShInstallsSeaweedFS(t *testing.T) {
	// Act
	raw := renderData(t, `mc_storage_ingress mc.example.com`)

	// Assert
	if strings.Contains(raw, "__") {
		t.Errorf("a placeholder is left:\n%s", raw)
	}
	var found bool
	for _, o := range allDocs(t, raw) {
		switch o["kind"] {
		case "Certificate":
			spec := o["spec"].(map[string]any)
			if spec["dnsNames"].([]any)[0] != "s3.mc.example.com" || spec["issuerRef"].(map[string]any)["name"] != "apps-acme-dns01" {
				t.Errorf("certificate spec = %v", spec)
			}
		case "IngressRoute":
			svc := o["spec"].(map[string]any)["routes"].([]any)[0].(map[string]any)["services"].([]any)[0].(map[string]any)
			found = svc["name"] == "seaweedfs-s3" && svc["namespace"] == "paas-storage" && svc["port"] == 8333
		}
	}
	if !found {
		t.Errorf("no route to seaweedfs-s3.paas-storage:8333:\n%s", raw)
	}
}

// Prometheus's /federate answers anyone who reaches it, so the route admits the Platform alone.
func TestFederateRouteAdmitsOnlyThePlatformAndOnlyTheFederatePath(t *testing.T) {
	// Act
	raw := renderData(t, `mc_federate_route storage mc.example.com 203.0.113.1/32 10.0.0.11/32`)

	// Assert
	kinds := map[string]map[string]any{}
	for _, o := range allDocs(t, raw) {
		kinds[o["kind"].(string)] = o["spec"].(map[string]any)
	}
	sources := kinds["Middleware"]["ipAllowList"].(map[string]any)["sourceRange"].([]any)
	if fmt.Sprint(sources) != "[203.0.113.1/32 10.0.0.11/32]" {
		t.Errorf("sourceRange = %v", sources)
	}
	route := kinds["IngressRoute"]["routes"].([]any)[0].(map[string]any)
	if route["match"] != "Host(`federate-storage.mc.example.com`) && Path(`/federate`)" {
		t.Errorf("match = %v", route["match"])
	}
	if mw := route["middlewares"].([]any)[0].(map[string]any)["name"]; mw != "federate-platform-only" {
		t.Errorf("middleware = %v", mw)
	}
	svc := route["services"].([]any)[0].(map[string]any)
	if svc["name"] != "prometheus" || svc["namespace"] != "monitoring" || svc["port"] != 9090 {
		t.Errorf("service = %v", svc)
	}
	if kinds["Certificate"]["dnsNames"].([]any)[0] != "federate-storage.mc.example.com" {
		t.Errorf("certificate = %v", kinds["Certificate"])
	}
}

// The outputs' roles pick the layout, each cluster's helmfile, and the Platform's NATS switch.
func TestEnvStepPicksTheHelmfileByRole(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	file := writeFile(t, dir, "outputs.json", `{"platform_domain":{"value":"mc.example.com"},"workload_cluster_ids":{"value":["w1"]},
"nodes":{"value":{"platform":{"role":"platform","arch":"amd64","ip":"203.0.113.1","private_ip":""},
"storage":{"role":"storage","arch":"amd64","ip":"203.0.113.5","private_ip":"10.0.0.5"},
"nats":{"role":"nats","arch":"amd64","ip":"203.0.113.6","private_ip":"10.0.0.6"},
"w1":{"role":"workload","arch":"amd64","ip":"203.0.113.2","private_ip":"10.0.0.2"}}}}`)
	for _, id := range []string{"platform", "storage", "nats", "w1"} {
		writeFile(t, dir, "kubeconfig-"+id, "")
	}

	for id, want := range map[string][]string{
		"platform": {"platform-cluster.yaml.gotmpl", "export MINERVA_DEDICATED_NATS_CLUSTER=nats"},
		"storage":  {"storage-cluster.yaml.gotmpl", "unset MINERVA_DEDICATED_NATS_CLUSTER"},
		"nats":     {"nats-cluster.yaml.gotmpl", "unset MINERVA_DEDICATED_NATS_CLUSTER"},
		"w1":       {"workload-cluster.yaml.gotmpl", "unset MINERVA_DEDICATED_NATS_CLUSTER"},
	} {
		// Act
		cmd := exec.Command("bash", "wire.sh", "env", id)
		cmd.Env = append(os.Environ(), "MINERVA_MC_OUTPUTS="+file, "MINERVA_MC_STATE="+dir)
		out, err := cmd.CombinedOutput()

		// Assert
		if err != nil {
			t.Fatalf("wire.sh env %s: %v\n%s", id, err, out)
		}
		for _, w := range want {
			if !strings.Contains(string(out), w) {
				t.Errorf("wire.sh env %s lacks %q:\n%s", id, w, out)
			}
		}
	}
}

// Who may connect to the NATS client port: every node the firewall admits to it, so a bare node
// (`clusters join`, then `verify` checks the NATS entrance from it) and the admin's workstation
// (e2e/devcluster against the real NATS) too. The admin ranges are no tofu output.
func TestValuesStepAdmitsBareNodesAndTheAdminToTheNATSClientPort(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	file := writeFile(t, dir, "outputs.json", `{"platform_domain":{"value":"mc.example.com"},"workload_cluster_ids":{"value":["w1"]},
"nodes":{"value":{"platform":{"role":"platform","arch":"amd64","ip":"203.0.113.1","private_ip":"10.0.0.1"},
"storage":{"role":"storage","arch":"amd64","ip":"203.0.113.5","private_ip":"10.0.0.5"},
"nats":{"role":"nats","arch":"amd64","ip":"203.0.113.6","private_ip":"10.0.0.6"},
"w1":{"role":"workload","arch":"amd64","ip":"203.0.113.2","private_ip":""},
"bare":{"role":"workload","arch":"amd64","bare":true,"ip":"203.0.113.9","private_ip":"10.0.0.9"}}}}`)
	mustRead(t, "wire.sh")
	script := `. ./wire.sh
load_outputs
require_image_registry() { IMAGE_REGISTRY=registry.test/x; }
issuer_of() { echo issuer; }
mc_render_shared() { :; }; mc_render_cluster() { :; }
mc_render_data_cluster() { echo "$1: ${MC_CLUSTER_CIDRS:-} | ${*:4}"; }
step_values`

	// Act
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = append(os.Environ(), "MINERVA_MC_OUTPUTS="+file, "MINERVA_MC_STATE="+dir, "MINERVA_MC_ADMIN_CIDRS=198.51.100.0/24")
	out, err := cmd.CombinedOutput()

	// Assert
	if err != nil {
		t.Fatalf("step_values: %v\n%s", err, out)
	}
	want := "nats: 203.0.113.1/32 203.0.113.2/32 | 10.0.0.1/32 203.0.113.9/32 10.0.0.9/32 198.51.100.0/24\n"
	if !strings.Contains(string(out), want) {
		t.Errorf("NATS clients: want %q in\n%s", want, out)
	}
	bad := exec.Command("bash", "-c", script)
	bad.Env = append(os.Environ(), "MINERVA_MC_OUTPUTS="+file, "MINERVA_MC_STATE="+dir, "MINERVA_MC_ADMIN_CIDRS=all")
	if out, err := bad.CombinedOutput(); err == nil || !strings.Contains(string(out), "MINERVA_MC_ADMIN_CIDRS") {
		t.Errorf("a malformed admin range must stop the step: %v\n%s", err, out)
	}
}
