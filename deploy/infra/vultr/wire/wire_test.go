// Package wire_test checks the offline parts of wire.sh: the renderers in lib.sh against the real
// parsers and charts. The cluster steps are run by hand against two k3s containers (README).
package wire_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/services/project"
)

// render runs one lib.sh function in bash and returns its stdout.
func render(t *testing.T, call string) string {
	t.Helper()
	// Read lib.sh from Go too: the test cache only tracks files the test process opens, not what the
	// bash child reads, so an edit to lib.sh would otherwise be served a stale "ok".
	mustRead(t, "lib.sh")
	out, err := exec.Command("bash", "-c", `set -euo pipefail; . lib.sh; `+call).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", call, err, out)
	}
	return string(out)
}

func parse(t *testing.T, doc string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := yaml.Unmarshal([]byte(doc), &m); err != nil {
		t.Fatalf("invalid YAML: %v\n%s", err, doc)
	}
	return m
}

func TestAuthConfigTrustsThePlatformIssuerAndMapsSubjectsToPlatformUsers(t *testing.T) {
	// Arrange / Act
	doc := render(t, `mc_auth_config https://kubernetes.default.svc.cluster.local https://api-platform.mc.example.com:6443/.well-known/openid-configuration "$(printf -- '-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----')" minerva-workload-api`)

	// Assert
	m := parse(t, doc)
	jwt := m["jwt"].([]any)[0].(map[string]any)
	issuer := jwt["issuer"].(map[string]any)
	if issuer["url"] != "https://kubernetes.default.svc.cluster.local" ||
		issuer["discoveryURL"] != "https://api-platform.mc.example.com:6443/.well-known/openid-configuration" {
		t.Errorf("issuer = %v", issuer)
	}
	if ca := issuer["certificateAuthority"].(string); !strings.HasPrefix(ca, "-----BEGIN CERTIFICATE-----") {
		t.Errorf("certificateAuthority lost its PEM framing: %q", ca)
	}
	if got := issuer["audiences"].([]any); len(got) != 1 || got[0] != "minerva-workload-api" {
		t.Errorf("audiences = %v", got)
	}
	mapping := jwt["claimMappings"].(map[string]any)["username"].(map[string]any)
	if mapping["claim"] != "sub" || mapping["prefix"] != "platform:" {
		t.Errorf("username mapping = %v (workload-rbac binds platform:system:serviceaccount:<ns>:<sa>)", mapping)
	}
}

func TestKubeconfigCarriesNoCredentialOnlyAProjectedTokenFile(t *testing.T) {
	// Arrange / Act
	doc := render(t, `mc_kubeconfig https://api-w1.mc.example.com:6443 Q0E= "$(mc_token_file w1)"`)

	// Assert
	if strings.Contains(doc, "client-key") || strings.Contains(doc, "token:") {
		t.Errorf("kubeconfig embeds a credential:\n%s", doc)
	}
	user := parse(t, doc)["users"].([]any)[0].(map[string]any)["user"].(map[string]any)
	if user["tokenFile"] != "/var/run/secrets/minerva-workload/w1/token" {
		t.Errorf("user = %v", user)
	}
}

func TestKubeClustersValuesMatchTheKeysTheServiceChartsDeclare(t *testing.T) {
	// Arrange
	chart := parse(t, mustRead(t, "../../../helm/application-admin/values.yaml"))["kubeClusters"].(map[string]any)

	// Act
	got := parse(t, render(t, `mc_kube_clusters_values kube-clusters minerva-workload-api w1 w2`))["kubeClusters"].(map[string]any)

	// Assert
	if got["tokenAudiencePrefix"] != "minerva-workload-api" {
		t.Errorf("tokenAudiencePrefix = %v", got["tokenAudiencePrefix"])
	}
	for key := range got {
		if _, ok := chart[key]; !ok {
			t.Errorf("kubeClusters.%s is not a key of the chart", key)
		}
	}
	ids := got["tokenClusterIDs"].([]any)
	if !reflect.DeepEqual(ids, []any{"w1", "w2"}) {
		t.Errorf("tokenClusterIDs = %v, want [w1 w2] and no default: a pure Platform has no default workload cluster", ids)
	}
}

func TestProjectAdminClustersParseWithTheRealParserAndLeaveTheSeededDefaultUnused(t *testing.T) {
	// Arrange / Act
	doc := render(t, `mc_project_admin_clusters mc.example.com amd64 w1=amd64=https://kubernetes.default.svc.w1 w2=arm64=https://kubernetes.default.svc.w2`)
	values := parse(t, doc)
	raw, err := json.Marshal(values["clusters"])
	if err != nil {
		t.Fatal(err)
	}
	clusters, err := project.ParseClusters(string(raw))

	// Assert
	if err != nil {
		t.Fatalf("project-admin would reject the clusters: %v\n%s", err, doc)
	}
	issuer := map[string]string{}
	arch := map[string]string{}
	for _, c := range clusters {
		issuer[c.ID] = c.OIDCIssuer
		arch[c.ID] = string(c.Arch)
	}
	// The Platform runs no workloads, so Projects must never land on "default".
	if values["defaultClusterUnused"] != true {
		t.Errorf("defaultClusterUnused = %v, want true", values["defaultClusterUnused"])
	}
	if arch["default"] != "amd64" || arch["w1"] != "amd64" || arch["w2"] != "arm64" {
		t.Errorf("arch = %v", arch)
	}
	if issuer["w1"] == issuer["w2"] {
		t.Errorf("both clusters share issuer %q, so (issuer, subject) bindings would collide (ADR-0097)", issuer["w1"])
	}
}

func TestWorkloadOverlaysSetOnlyKeysTheirChartsDeclare(t *testing.T) {
	releases := strings.Fields(strings.TrimSpace(render(t, `echo "$MC_WORKLOAD_OVERLAYS"`)))
	if len(releases) == 0 {
		t.Fatal("no overlay releases listed")
	}
	for _, name := range releases {
		// Arrange
		chart := parse(t, mustRead(t, filepath.Join("../../../helm", name, "values.yaml")))

		// Act
		overlay := parse(t, render(t, `mc_workload_values `+name+` mc.example.com w1 amd64`))

		// Assert
		if len(overlay) == 0 {
			t.Errorf("%s is listed as having an overlay but renders none", name)
		}
		assertDeclared(t, name, chart, overlay)
	}
}

// assertDeclared fails for a key the chart's values.yaml does not declare, one level into maps the
// chart declares with keys (a map declared empty takes any keys). Traefik's values belong to the
// upstream chart and are checked by rendering it instead.
func assertDeclared(t *testing.T, name string, chart, overlay map[string]any) {
	t.Helper()
	if name == "traefik" {
		return
	}
	for key, value := range overlay {
		declared, ok := chart[key]
		if !ok {
			t.Errorf("%s overlay sets %q, which the chart's values.yaml does not declare", name, key)
			continue
		}
		inner, innerOK := value.(map[string]any)
		declaredInner, declaredOK := declared.(map[string]any)
		if !innerOK || !declaredOK || len(declaredInner) == 0 {
			continue
		}
		for k := range inner {
			if _, ok := declaredInner[k]; !ok {
				t.Errorf("%s overlay sets %s.%s, which the chart's values.yaml does not declare", name, key, k)
			}
		}
	}
}

// SEC-018: the nodes' public addresses are outside every private range, and the Platform's NSG
// admits what a workload node sends, so tenant egress to them is limited to the public ports.
func TestWorkloadOrchestratorLimitsTenantEgressToTheNodesPublicPorts(t *testing.T) {
	// Act
	overlay := parse(t, render(t, `MC_EGRESS_PORT_LIMITS=$(mc_egress_port_limits 203.0.113.1 203.0.113.2 203.0.113.3)
mc_workload_values orchestrator mc.example.com w1 amd64`))

	// Assert
	limits, _ := overlay["config"].(map[string]any)["egressPortLimits"].([]any)
	var got []string
	for _, l := range limits {
		m := l.(map[string]any)
		got = append(got, fmt.Sprint(m["cidr"], " ", m["ports"]))
	}
	want := []string{"203.0.113.1/32 [80 443 4222]", "203.0.113.2/32 [80 443]", "203.0.113.3/32 [80 443]"}
	if !slices.Equal(got, want) {
		t.Errorf("config.egressPortLimits = %v, want %v", got, want)
	}
}

func TestValuesStepGivesEveryWorkloadClusterTheNodesPublicAddresses(t *testing.T) {
	mustRead(t, "wire.sh")
	mustRead(t, "lib.sh")
	script := `. ./wire.sh
require_image_registry() { IMAGE_REGISTRY=registry.test/x; }
issuer_of() { echo issuer; }
node() { case "$2" in arch) echo amd64 ;; ip) [ "$1" != "$MISSING" ] && echo "ip-$1" ;; esac; }
mc_render_shared() { :; }
mc_render_cluster() { echo "$1 ${MC_EGRESS_PORT_LIMITS:-}"; }
client_ids() { echo platform w1 w2; }
STATE=$(mktemp -d) PD=mc.example.com IDS="w1 w2" PLATFORM_ARCH=amd64 AUDIENCE_PREFIX=a
step_values`

	// Act
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = append(os.Environ(), "MISSING=none")
	out, err := cmd.CombinedOutput()
	missing := exec.Command("bash", "-c", script)
	missing.Env = append(os.Environ(), "MISSING=w2")
	missingOut, missingErr := missing.CombinedOutput()

	// Assert
	limits := "[{cidr: ip-platform/32, ports: [80, 443, 4222]}, {cidr: ip-w1/32, ports: [80, 443]}, {cidr: ip-w2/32, ports: [80, 443]}]"
	for _, id := range []string{"w1", "w2"} {
		if err != nil || !strings.Contains(string(out), id+" "+limits) {
			t.Errorf("%s did not get the limits (%v):\n%s", id, err, out)
		}
	}
	if missingErr == nil || !strings.Contains(string(missingOut), "no ip output for w2") {
		t.Errorf("a missing address must stop the step: %v\n%s", missingErr, missingOut)
	}
}

func TestWorkloadOverlaysNameThisClustersDomainAndNeverALiteralPlaceholder(t *testing.T) {
	// Arrange / Act
	orch := render(t, `mc_workload_values orchestrator mc.example.com w1 amd64`)
	build := render(t, `mc_workload_values build-controller mc.example.com w2 arm64`)

	// Assert
	if !strings.Contains(orch, "appsBaseDomain: w1.apps.mc.example.com") {
		t.Errorf("orchestrator overlay lacks the cluster's tenant domain:\n%s", orch)
	}
	// The worker attributes a workload build-controller's events to its service group, and the
	// sender names itself "build" like the Platform's.
	if strings.Contains(build, "sourceService") {
		t.Errorf("build-controller must keep the chart's default notification source:\n%s", build)
	}
	if !strings.Contains(orch, "169.254.0.0/16") {
		t.Error("tenant egress must deny the cloud metadata service")
	}
	for _, doc := range []string{orch, build} {
		if strings.Contains(doc, "minerva.example") || strings.Contains(doc, "localtest") {
			t.Errorf("a dev or placeholder name leaked in:\n%s", doc)
		}
	}
}

func TestEveryOverlayReleaseIsInTheWorkloadManifest(t *testing.T) {
	manifest := mustRead(t, "../../../dev/cluster/stack-values/releases-workload.tsv")
	for _, name := range strings.Fields(strings.TrimSpace(render(t, `echo "$MC_WORKLOAD_OVERLAYS"`))) {
		if !strings.Contains(manifest, "\n"+name+" ") {
			t.Errorf("overlay for %s, which is not installed on a workload cluster", name)
		}
	}
}

func TestWireScriptParsesAndNeverPrintsTokens(t *testing.T) {
	// Act
	if out, err := exec.Command("bash", "-n", "wire.sh").CombinedOutput(); err != nil {
		t.Fatalf("bash -n: %v\n%s", err, out)
	}

	// Assert
	src := mustRead(t, "wire.sh")
	if strings.Contains(src, "set -x") || strings.Contains(src, "CLOUDFLARE_API_TOKEN") || strings.Contains(src, "VULTR_API_KEY") {
		t.Error("wire.sh must not trace or touch provider tokens")
	}
}

// The workload orchestrator's changes are only audited if it is told where audit-writer is: the
// workload entryPoint, like its notifications, with the same Hydra client.
func TestWorkloadOrchestratorSendsAuditEventsToTheWorkloadEntryPoint(t *testing.T) {
	// Act
	overlay := parse(t, render(t, `mc_workload_values orchestrator mc.example.com w1 amd64`))

	// Assert
	audit, _ := overlay["audit"].(map[string]any)
	notification := overlay["notification"].(map[string]any)
	if audit["writerAddr"] != "workload.mc.example.com:8002" || audit["writerAddr"] != notification["workerAddr"] {
		t.Errorf("audit.writerAddr = %v, want the workload entryPoint %v", audit["writerAddr"], notification["workerAddr"])
	}
}

// A build-controller left at the chart's default would run Buildpacks and amd64 images on the Arm
// cluster (ADR-0144).
func TestBuildControllerIsToldItsClustersArchitecture(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		// Act
		overlay := parse(t, render(t, `mc_workload_values build-controller mc.example.com w2 `+arch))

		// Assert
		if got := overlay["config"].(map[string]any)["arch"]; got != arch {
			t.Errorf("config.arch = %v, want %s", got, arch)
		}
	}
}

// Every controller whose connections to the Platform are TLS with the private CA must mount it, in a
// Namespace where wire.sh creates the ConfigMap.
func TestEveryPlatformClientMountsThePlatformCAThatWireShDelivers(t *testing.T) {
	manifest := mustRead(t, "../../../dev/cluster/stack-values/releases-workload.tsv")
	delivered := strings.Fields(render(t, `echo "$MC_PLATFORM_CA_NAMESPACES"`))
	for _, name := range []string{"orchestrator", "build-controller", "database-backup-credentials", "workload-auth", "function"} {
		// Act
		overlay := parse(t, render(t, `mc_workload_values `+name+` mc.example.com w1 amd64`))

		// Assert
		ca, _ := overlay["platformCA"].(map[string]any)
		if ca["configMapName"] != "platform-ca" {
			t.Errorf("%s overlay: platformCA = %v, want configMapName platform-ca", name, overlay["platformCA"])
		}
		var namespace string
		for line := range strings.Lines(manifest) {
			if f := strings.Fields(line); len(f) >= 3 && f[0] == name {
				namespace = f[2]
			}
		}
		if !slices.Contains(delivered, namespace) {
			t.Errorf("%s runs in %q, where wire.sh creates no platform-ca (%v)", name, namespace, delivered)
		}
	}
}

// The Barman Cloud plugin cannot be handed a private CA, so WAL and backups go to the publicly
// certified S3 host.
func TestDatabaseBackupsUseThePubliclyCertifiedS3Host(t *testing.T) {
	// Act
	overlay := parse(t, render(t, `mc_workload_values orchestrator mc.example.com w1 amd64`))

	// Assert
	endpoint := overlay["database"].(map[string]any)["backup"].(map[string]any)["endpointURL"]
	if endpoint != "https://s3.mc.example.com" {
		t.Errorf("database.backup.endpointURL = %v", endpoint)
	}
}

func TestPlatformOverlaysSetOnlyDeclaredKeysOfPlatformReleases(t *testing.T) {
	manifest := mustRead(t, "../../../dev/cluster/stack-values/releases-platform.tsv")
	releases := strings.Fields(render(t, `echo "$MC_PLATFORM_OVERLAYS"`))
	if len(releases) == 0 {
		t.Fatal("no Platform overlay releases listed")
	}
	for _, name := range releases {
		// Arrange
		chart := parse(t, mustRead(t, filepath.Join("../../../helm", name, "values.yaml")))

		// Act
		overlay := parse(t, render(t, `mc_platform_values `+name+` mc.example.com`))

		// Assert
		if len(overlay) == 0 {
			t.Errorf("%s is listed as having an overlay but renders none", name)
		}
		assertDeclared(t, name, chart, overlay)
		if !strings.Contains(manifest, "\n"+name+" ") {
			t.Errorf("overlay for %s, which is not installed on the Platform", name)
		}
	}
}

// wire.sh writes one file per release: a Platform overlay must not be overwritten by the generated
// kubeClusters or clusters files.
func TestNoPlatformOverlayCollidesWithAGeneratedValuesFile(t *testing.T) {
	generated := []string{"project-admin"}
	for line := range strings.Lines(mustRead(t, "../../../dev/cluster/stack-values/kube-clusters.tsv")) {
		if f := strings.Fields(line); len(f) >= 3 && !strings.HasPrefix(f[0], "#") {
			generated = append(generated, f[0])
		}
	}
	for _, name := range strings.Fields(render(t, `echo "$MC_PLATFORM_OVERLAYS"`)) {
		if slices.Contains(generated, name) {
			t.Errorf("%s has both a Platform overlay and a generated values file", name)
		}
	}
}

type traefikDeployment struct {
	Kind string `yaml:"kind"`
	Spec struct {
		Strategy struct {
			RollingUpdate struct {
				MaxSurge       any `yaml:"maxSurge"`
				MaxUnavailable any `yaml:"maxUnavailable"`
			} `yaml:"rollingUpdate"`
		} `yaml:"strategy"`
		Template struct {
			Spec struct {
				Containers []struct {
					Ports []struct {
						Name     string `yaml:"name"`
						HostPort int    `yaml:"hostPort"`
					} `yaml:"ports"`
				} `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

// renderTraefik renders the real chart with an overlay: its host ports by name and the Deployment.
func renderTraefik(t *testing.T, overlay string) (map[string]int, traefikDeployment, string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "traefik.yaml")
	if err := os.WriteFile(file, []byte(overlay), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("helm", "template", "traefik", "../../../helm/traefik", "--namespace", "traefik",
		"--set", "webTLS.terminatedUpstream=true", "-f", file).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	decoder := yaml.NewDecoder(strings.NewReader(string(out)))
	hostPorts := map[string]int{}
	var deployment traefikDeployment
	for {
		var doc yaml.Node
		if err := decoder.Decode(&doc); err != nil {
			break
		}
		var obj traefikDeployment
		if err := doc.Decode(&obj); err != nil || obj.Kind != "Deployment" {
			continue
		}
		deployment = obj
		for _, p := range obj.Spec.Template.Spec.Containers[0].Ports {
			if p.HostPort != 0 {
				hostPorts[p.Name] = p.HostPort
			}
		}
	}
	return hostPorts, deployment, string(out)
}

// k3s runs with servicelb disabled, so Traefik takes the node's ports itself. On the Platform, 80
// and 443 belong to Caddy.
func TestPlatformTraefikTakesTheNodePortsAndLeaves80And443ToCaddy(t *testing.T) {
	// Act
	hostPorts, deployment, out := renderTraefik(t, render(t, `mc_platform_values traefik mc.example.com`))

	// Assert
	want := map[string]int{"web": 8000, "workload": 8002, "tenantnats": 4222}
	if !maps.Equal(hostPorts, want) {
		t.Errorf("hostPorts = %v, want %v", hostPorts, want)
	}
	assertReplacesInPlace(t, deployment)
	if !strings.Contains(out, "Host(`s3.mc.example.com`)") || strings.Contains(out, "Host(`s3.minerva.example`)") {
		t.Error("the public routers must answer for the installation's domain")
	}
	if strings.Contains(out, "type: LoadBalancer") {
		t.Error("nothing assigns a load balancer address, so a LoadBalancer Service never becomes ready")
	}
}

func TestWorkloadTraefikTakesTheTenantPorts(t *testing.T) {
	// Act
	hostPorts, deployment, out := renderTraefik(t, render(t, `mc_workload_values traefik mc.example.com w1 amd64`))

	// Assert
	want := map[string]int{"apps": 443, "appshttp": 80}
	if !maps.Equal(hostPorts, want) {
		t.Errorf("hostPorts = %v, want %v", hostPorts, want)
	}
	assertReplacesInPlace(t, deployment)
	if strings.Contains(out, "type: LoadBalancer") {
		t.Error("a LoadBalancer Service never becomes ready here")
	}
}

// A new Pod cannot take a host port the old one holds, so on one node the rollout must stop the old
// Pod first.
func assertReplacesInPlace(t *testing.T, d traefikDeployment) {
	t.Helper()
	r := d.Spec.Strategy.RollingUpdate
	if r.MaxSurge != 0 || r.MaxUnavailable != 1 {
		t.Errorf("rollingUpdate maxSurge=%v maxUnavailable=%v, want 0 and 1", r.MaxSurge, r.MaxUnavailable)
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type rbacObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
}

// renderRBAC renders the real workload-rbac chart with an overlay, as helmfile installs it.
func renderRBAC(t *testing.T, args ...string) []rbacObject {
	t.Helper()
	out, err := exec.Command("helm", append([]string{"template", "workload-rbac", "../../../helm/workload-rbac", "--namespace", "paas-system"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	var objects []rbacObject
	decoder := yaml.NewDecoder(strings.NewReader(string(out)))
	for {
		var o rbacObject
		if err := decoder.Decode(&o); err != nil {
			return objects
		}
		if o.Kind != "" {
			objects = append(objects, o)
		}
	}
}

func overlayFile(t *testing.T, content string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "overlay.yaml")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func clusterRoles(objects []rbacObject) []string {
	var names []string
	for _, o := range objects {
		if o.Kind == "ClusterRole" {
			names = append(names, o.Metadata.Name)
		}
	}
	slices.Sort(names)
	return names
}

// The storage charts create their own ServiceAccounts, so workload-rbac creating them too makes
// `helm install` fail on ownership. The Platform runs no tenant workloads: only storage-controller
// and storage-admin hold cluster-wide rights on its own apiserver (the GitHub App's Namespaced
// Roles are TestPlatformRBACGrantsTheGitHubInstallationLinks).
func TestPlatformRBACGrantsOnlyStorageAndCreatesNoServiceAccount(t *testing.T) {
	// Act
	objects := renderRBAC(t, "-f", overlayFile(t, render(t, `mc_platform_values workload-rbac mc.example.com`)))

	// Assert
	if got := clusterRoles(objects); strings.Join(got, ",") != "storage-admin,storage-controller" {
		t.Errorf("ClusterRoles = %v", got)
	}
	cellSecretRBAC := 0
	for _, o := range objects {
		namespaced := o.Kind == "Role" || o.Kind == "RoleBinding"
		if o.Kind == "ServiceAccount" || (o.Metadata.Namespace != "" && !namespaced) {
			t.Errorf("%s %s/%s: want no ServiceAccount and only Roles in a Namespace", o.Kind, o.Metadata.Namespace, o.Metadata.Name)
		}
		if namespaced && o.Metadata.Name == "storage-cell-secret-reader" && o.Metadata.Namespace == "storage" {
			cellSecretRBAC++
		}
	}
	// Without it neither process can read the default StorageCell's keys (ADR-0148).
	if cellSecretRBAC != 2 {
		t.Errorf("found %d of the Role and RoleBinding storage/storage-cell-secret-reader, want both", cellSecretRBAC)
	}
}

// The chart leaves database, kv, function and workloadobs off by default; the dev stack turns them on
// in its shared values, so a workload overlay without them leaves those Platform services forbidden.
// Storage is the exception: Buckets and StorageCells live on the Platform, and neither Storage
// process gets a credential for a workload cluster (kube-clusters.tsv).
func TestWorkloadRBACGrantsEveryComponentIntoNamespacesThatExist(t *testing.T) {
	// Arrange
	dev := renderRBAC(t, "-f", "../../../dev/cluster/stack-values/workload-rbac.yaml", "--set", "components.storage=false")
	existing := append(strings.Fields(render(t, `echo "$MC_WORKLOAD_RBAC_NAMESPACES"`)), "paas-system")

	// Act
	objects := renderRBAC(t, "-f", overlayFile(t, render(t, `mc_workload_values workload-rbac mc.example.com w1 amd64`)))

	// Assert
	if got, want := clusterRoles(objects), clusterRoles(dev); !slices.Equal(got, want) {
		t.Errorf("ClusterRoles = %v\nwant the dev stack's %v", got, want)
	}
	for _, o := range objects {
		if o.Kind == "ServiceAccount" {
			t.Errorf("ServiceAccount %s: the Platform's services are Users here", o.Metadata.Name)
		}
		if ns := o.Metadata.Namespace; ns != "" && !slices.Contains(existing, ns) {
			t.Errorf("%s %s needs Namespace %q, which nothing creates before this release", o.Kind, o.Metadata.Name, ns)
		}
	}
}

// valuesStep runs step_values on a state directory, with tofu and the renderers stubbed.
func valuesStep(t *testing.T, state string) string {
	t.Helper()
	mustRead(t, "wire.sh")
	mustRead(t, "lib.sh")
	script := `set -euo pipefail
. ./wire.sh
require_image_registry() { IMAGE_REGISTRY=registry.test/x; }
issuer_of() { echo https://issuer; }
node() { case "$2" in arch) echo amd64 ;; ip) echo 203.0.113.9 ;; esac; }
client_ids() { echo platform w1; }
admin_cidrs() { :; }
mc_cidrs() { echo "$1/32"; }
private_ip_of() { echo ""; }
kc() { echo ./wire.sh; } # step_env only asks that the kubeconfig is a file
STATE=$1 PD=mc.example.com IDS=w1 DATA_IDS= PLATFORM_ARCH=amd64 AUDIENCE_PREFIX=a
step_values
step_env w1`
	out, err := exec.Command("bash", "-c", script, "bash", state).CombinedOutput()
	if err != nil {
		t.Fatalf("step_values: %v\n%s", err, out)
	}
	return string(out)
}

// `clusters join` takes <valuesDir>/base, shared and <id>/{generated,values,bootstrap}, so the
// state directory is that tree, and a second run keeps what it had.
func TestValuesStepWritesTheTreeClustersJoinReads(t *testing.T) {
	state := t.TempDir()
	valuesStep(t, state)

	out := valuesStep(t, state)

	for _, file := range []string{"work/base/traefik.yaml", "work/shared/traefik.yaml",
		"work/platform/generated/project-admin.yaml", "work/w1/generated/orchestrator.yaml", "work/w1/values/orchestrator.yaml"} {
		if _, err := os.Stat(filepath.Join(state, file)); err != nil {
			t.Error(err)
		}
	}
	for _, line := range []string{"MINERVA_GENERATED_VALUES_DIR=" + state + "/work/w1/generated",
		"MINERVA_BASE_VALUES_DIR=" + state + "/work/base", "MINERVA_VALUES_DIR=" + state + "/work/shared"} {
		if !strings.Contains(out, line) {
			t.Errorf("env lacks %s:\n%s", line, out)
		}
	}
	// project-admin's values layer only has what is appended, once.
	if got := mustRead(t, filepath.Join(state, "work/platform/values/project-admin.yaml")); strings.Count(got, "otlpEndpoint:") > 1 {
		t.Errorf("appended twice:\n%s", got)
	}
}

// A cluster join added is not in tofu's outputs, so writing the lists again would drop it.
func TestValuesStepLeavesTheGeneratedLayersOfAJoinedInstallationAlone(t *testing.T) {
	state := t.TempDir()
	valuesStep(t, state)
	project := filepath.Join(state, "work/platform/generated/project-admin.yaml")
	if err := os.WriteFile(project, []byte("clusters: [joined]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(state, "work/bare"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "work/bare/connection.yaml"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := valuesStep(t, state)

	if got := mustRead(t, project); got != "clusters: [joined]\n" {
		t.Errorf("project-admin was rewritten:\n%s", got)
	}
	if !strings.Contains(out, "bare") {
		t.Errorf("the step does not say why:\n%s", out)
	}
}

// A state directory rebuilt from the saved keys has the bootstrap's values but not their merged
// copy. helmfile skips a missing layer, and every release went back to its placeholder client.
func TestValuesStepKeepsWhatTheBootstrapSaved(t *testing.T) {
	state := t.TempDir()
	for file, content := range map[string]string{
		"audit-admin/hydra-client.yaml":              "hydra: platform-client\n",
		"clusters/w1/orchestrator/hydra-client.yaml": "hydra: w1-client\n",
	} {
		path := filepath.Join(state, "bootstrap/stack-secrets/overlays", file)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	valuesStep(t, state)

	for file, want := range map[string]string{
		"work/platform/bootstrap/audit-admin.yaml": "platform-client",
		"work/w1/bootstrap/orchestrator.yaml":      "w1-client",
	} {
		if got, err := os.ReadFile(filepath.Join(state, file)); err != nil || !strings.Contains(string(got), want) {
			t.Errorf("%s = %q, %v; want %s", file, got, err, want)
		}
	}
}
