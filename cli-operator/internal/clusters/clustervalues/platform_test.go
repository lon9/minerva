package clustervalues

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/project"
)

const repoRoot = "../../../.."

// kubeReleases is the first column of the list join reads, so that a release
// added there is rendered and checked here.
func kubeReleases(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(repoRoot + "/deploy/dev/cluster/stack-values/kube-clusters.tsv")
	if err != nil {
		t.Fatal(err)
	}
	var releases []string
	for _, line := range strings.Split(string(raw), "\n") {
		if fields := strings.Fields(line); len(fields) > 0 && !strings.HasPrefix(fields[0], "#") {
			releases = append(releases, fields[0])
		}
	}
	return releases
}

func defaultRegistration() *projectv1.ClusterInfo {
	return &projectv1.ClusterInfo{
		ClusterId: "default", Arch: "arm64", State: "ACTIVE", ApiServerUrl: "https://kubernetes.default.svc",
		OidcIssuer: "https://platform.issuer.test", JwksUrl: "http://k8s-oidc-proxy.iam.svc:8118/openid/v1/jwks",
	}
}

// platformInput joins w3 to an installation that has w2.
func platformInput(t *testing.T, defaultRuns bool) PlatformInput {
	t.Helper()
	platform := platformFile("198.51.100.1")
	platform.DefaultRunsWorkloads = &defaultRuns
	return PlatformInput{
		Inventory: Inventory{Platform: platform, Clusters: map[string]Connection{
			"w2": connection(t, "w2"), "w3": connection(t, "w3"),
		}},
		Registered: []*projectv1.ClusterInfo{
			{ClusterId: "w2", Arch: "arm64", State: "ACTIVE", ApiServerUrl: "https://api-w2.test:6443",
				OidcIssuer: "https://w2.issuer.test", JwksUrl: "https://api-w2.test:6443/openid/v1/jwks"},
			defaultRegistration(),
		},
		JoiningID: "w3", JoiningArch: "amd64", JoiningIssuer: "https://w3.issuer.test",
		Capacity:       clusterconfig.Capacity{PlacementUnits: 100, CapacityUnits: 200},
		AudiencePrefix: "minerva-workload-api",
		KubeReleases:   kubeReleases(t),
		PlatformCA:     testCA(t),
	}
}

func mustRenderPlatform(t *testing.T, in PlatformInput) PlatformWiring {
	t.Helper()
	wiring, err := RenderPlatform(in)
	if err != nil {
		t.Fatalf("RenderPlatform: %v", err)
	}
	return wiring
}

// registeredBy reads the generated list with project-admin's own parser: what
// it refuses would stop project-admin at its start.
func registeredBy(t *testing.T, wiring PlatformWiring) (map[string]map[string]any, bool) {
	t.Helper()
	var values struct {
		Clusters             []map[string]any `yaml:"clusters"`
		DefaultClusterUnused *bool            `yaml:"defaultClusterUnused"`
	}
	if err := yaml.Unmarshal(wiring.Files["project-admin"], &values); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(values.Clusters)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := project.ParseClusters(string(raw)); err != nil {
		t.Fatalf("project-admin refuses the list: %v\n%s", err, raw)
	}
	if values.DefaultClusterUnused == nil {
		t.Fatal("defaultClusterUnused must be written either way: a lower layer may set it")
	}
	byID := map[string]map[string]any{}
	for _, cluster := range values.Clusters {
		byID[cluster["id"].(string)] = cluster
	}
	return byID, *values.DefaultClusterUnused
}

func TestRenderPlatform_RegistersEveryClusterAndKeepsTheOthersAsTheyAre(t *testing.T) {
	clusters, unused := registeredBy(t, mustRenderPlatform(t, platformInput(t, false)))

	if !unused {
		t.Error("defaultClusterUnused = false for a Platform that runs no workloads")
	}
	// A change of any connection field would drop that cluster's verification.
	w2 := clusters["w2"]
	for field, want := range map[string]any{
		"arch": "arm64", "api_server_url": "https://api-w2.test:6443", "oidc_issuer": "https://w2.issuer.test",
		"jwks_url": "https://api-w2.test:6443/openid/v1/jwks",
	} {
		if w2[field] != want {
			t.Errorf("w2 %s = %v, want %v", field, w2[field], want)
		}
	}
	if got := clusters["default"]["jwks_url"]; got != "http://k8s-oidc-proxy.iam.svc:8118/openid/v1/jwks" {
		t.Errorf("default jwks_url = %v, want the registered one", got)
	}
	w3 := clusters["w3"]
	for field, want := range map[string]any{
		"arch": "amd64", "api_server_url": "https://api-w3.test:6443", "oidc_issuer": "https://w3.issuer.test",
		"jwks_url": "https://api-w3.test:6443/openid/v1/jwks", "placement_units": 100, "capacity_units": 200,
	} {
		if w3[field] != want {
			t.Errorf("w3 %s = %v, want %v", field, w3[field], want)
		}
	}
	if _, set := w3["function_capacity"]; set {
		t.Error("a line left out must stay left out, to take the default")
	}
	// The lines are the database's once a cluster is registered.
	if _, set := w2["capacity_units"]; set {
		t.Error("w2 has lines")
	}
}

func TestRenderPlatform_ARerunDoesNotSendTheLinesAgain(t *testing.T) {
	in := platformInput(t, false)
	in.Registered = append(in.Registered, &projectv1.ClusterInfo{
		ClusterId: "w3", Arch: "amd64", State: "STANDBY", ApiServerUrl: "https://api-w3.test:6443",
		OidcIssuer: "https://w3.issuer.test", JwksUrl: "https://api-w3.test:6443/openid/v1/jwks"})

	clusters, _ := registeredBy(t, mustRenderPlatform(t, in))

	if _, set := clusters["w3"]["capacity_units"]; set {
		t.Errorf("w3 = %v", clusters["w3"])
	}
}

func TestRenderPlatform_GivesEveryServiceAKubeconfigPerCluster(t *testing.T) {
	for _, defaultRuns := range []bool{false, true} {
		wiring := mustRenderPlatform(t, platformInput(t, defaultRuns))

		wantKeys := []string{"w2.kubeconfig", "w3.kubeconfig"}
		if defaultRuns {
			wantKeys = append([]string{"default.kubeconfig"}, wantKeys...)
		}
		var keys []string
		for key := range wiring.Kubeconfigs {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		if !slices.Equal(keys, wantKeys) {
			t.Fatalf("defaultRuns=%t: keys = %v, want %v", defaultRuns, keys, wantKeys)
		}
		config, err := clientcmd.Load([]byte(wiring.Kubeconfigs["w3.kubeconfig"]))
		if err != nil {
			t.Fatal(err)
		}
		current := config.Contexts[config.CurrentContext]
		cluster, user := config.Clusters[current.Cluster], config.AuthInfos[current.AuthInfo]
		if cluster.Server != "https://api-w3.test:6443" ||
			!bytes.Equal(cluster.CertificateAuthorityData, []byte(wiring.cas["w3"])) {
			t.Errorf("cluster = %+v", cluster)
		}
		// The Secret holds no credential: the Pod's projected token is the credential.
		if user.TokenFile != "/var/run/secrets/minerva-workload/w3/token" || user.Token != "" || len(user.ClientKeyData) > 0 {
			t.Errorf("user = %+v", user)
		}
		if defaultRuns {
			config, err := clientcmd.Load([]byte(wiring.Kubeconfigs["default.kubeconfig"]))
			if err != nil {
				t.Fatal(err)
			}
			current := config.Contexts[config.CurrentContext]
			if got := config.Clusters[current.Cluster].Server; got != "https://kubernetes.default.svc" {
				t.Errorf("default server = %s", got)
			}
			if got := config.AuthInfos[current.AuthInfo].TokenFile; got != "/var/run/secrets/kubernetes.io/serviceaccount/token" {
				t.Errorf("default tokenFile = %s", got)
			}
		}
	}
}

func TestRenderPlatform_TrustsEveryWorkloadClustersCAAndNoOther(t *testing.T) {
	in := platformInput(t, false)

	wiring := mustRenderPlatform(t, in)

	want := in.Inventory.Clusters["w2"].CAData + in.Inventory.Clusters["w3"].CAData
	if wiring.CABundle != want {
		t.Errorf("bundle =\n%s\nwant\n%s", wiring.CABundle, want)
	}
	// A PEM that does not end its last line must not run into the next.
	short := in.Inventory.Clusters["w2"]
	short.CAData = strings.TrimSuffix(short.CAData, "\n")
	in.Inventory.Clusters["w2"] = short
	if got := mustRenderPlatform(t, in).CABundle; got != want {
		t.Errorf("bundle of a PEM without a final newline =\n%s", got)
	}
}

// Where "default" runs workloads, its keys may be read from its apiserver,
// which nothing but this bundle makes IAM Admin trust.
func TestRenderPlatform_TrustsTheCAOfASharedPlatformCluster(t *testing.T) {
	in := platformInput(t, true)

	wiring := mustRenderPlatform(t, in)

	want := in.PlatformCA + in.Inventory.Clusters["w2"].CAData + in.Inventory.Clusters["w3"].CAData
	if wiring.CABundle != want {
		t.Errorf("bundle =\n%s\nwant\n%s", wiring.CABundle, want)
	}
}

// The orchestrator of "default" limits its tenants as the others do. Nothing
// else of its values is join's.
func TestRenderPlatform_LimitsTheEgressOfASharedPlatformCluster(t *testing.T) {
	in := platformInput(t, true)
	w3 := in.Inventory.Clusters["w3"]
	w3.PublicAddresses = addresses("192.0.2.10")
	in.Inventory.Clusters["w3"] = w3

	wiring := mustRenderPlatform(t, in)

	want := platformHeader + `config:
  egressPortLimits:
    - cidr: 198.51.100.1/32
      ports: [80, 443, 4222]
    - cidr: 192.0.2.10/32
      ports: [80, 443]
`
	if got := string(wiring.Files["orchestrator"]); got != want {
		t.Errorf("orchestrator =\n%s\nwant\n%s", got, want)
	}
	if _, ok := mustRenderPlatform(t, platformInput(t, false)).Files["orchestrator"]; ok {
		t.Error("a Platform that runs no workloads has no orchestrator to limit")
	}
}

func TestRenderPlatform_RefusesWhatItCannotRender(t *testing.T) {
	for name, breakIt := range map[string]func(*PlatformInput){
		"no registration of default": func(in *PlatformInput) { in.Registered = in.Registered[:1] },
		"no registration of another": func(in *PlatformInput) { in.Registered = in.Registered[1:] },
		"no connection of the joined": func(in *PlatformInput) {
			delete(in.Inventory.Clusters, "w3")
		},
		"no CA of a shared Platform cluster": func(in *PlatformInput) {
			runs := true
			in.Inventory.Platform.DefaultRunsWorkloads, in.PlatformCA = &runs, ""
		},
		"no CA of the joined": func(in *PlatformInput) {
			c := in.Inventory.Clusters["w3"]
			c.CAData = ""
			in.Inventory.Clusters["w3"] = c
		},
		"no issuer":          func(in *PlatformInput) { in.JoiningIssuer = "" },
		"no audience prefix": func(in *PlatformInput) { in.AudiencePrefix = "" },
		"no release":         func(in *PlatformInput) { in.KubeReleases = nil },
	} {
		t.Run(name, func(t *testing.T) {
			in := platformInput(t, false)
			breakIt(&in)

			if _, err := RenderPlatform(in); err == nil {
				t.Fatal("no error")
			}
		})
	}
}

// helm renders each chart with the generated layer over the dev stack's values,
// which hold what the charts require.
func helmTemplate(t *testing.T, release string, generated []byte) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), release+".yaml")
	if err := os.WriteFile(file, generated, 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"template", release, repoRoot + "/deploy/helm/" + release, "--namespace", "ns"}
	// _global.yaml first, as every install path passes it.
	for _, name := range []string{"_global", release} {
		base := repoRoot + "/deploy/dev/cluster/stack-values/" + name + ".yaml"
		if _, err := os.Stat(base); err == nil {
			args = append(args, "-f", base)
		}
	}
	out, err := exec.Command("helm", append(args, "-f", file)...).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template %s: %v\n%s", release, err, out)
	}
	return string(out)
}

func TestRenderPlatform_TheChartsAcceptTheValues(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}
	wiring := mustRenderPlatform(t, platformInput(t, true))
	// The orchestrator's holds its limits alone, over the operator's values.
	if len(wiring.Files) != len(kubeReleases(t))+3 {
		t.Fatalf("files = %d, want the kube releases, project-admin, iam-admin and orchestrator", len(wiring.Files))
	}

	for _, release := range kubeReleases(t) {
		out := helmTemplate(t, release, wiring.Files[release])
		for _, want := range []string{
			`secretName: "kube-clusters"`, `audience: "minerva-workload-api-w2"`, `audience: "minerva-workload-api-w3"`,
			// Where each kubeconfig's tokenFile points.
			"mountPath: " + workloadTokenDir, `path: "w2/token"`, `path: "w3/token"`,
		} {
			if !strings.Contains(out, want) {
				t.Errorf("%s lacks %s", release, want)
			}
		}
		if strings.Contains(out, "minerva-workload-api-default") {
			t.Errorf("%s mounts a token for the Platform's own cluster", release)
		}
	}
	if out := helmTemplate(t, "project-admin", wiring.Files["project-admin"]); !strings.Contains(out, "PROJECT_ADMIN_CLUSTERS_FILE") ||
		!strings.Contains(out, "w3.issuer.test") {
		t.Errorf("project-admin does not take the clusters")
	}
	if out := helmTemplate(t, "iam-admin", wiring.Files["iam-admin"]); !strings.Contains(out, "IAM_ADMIN_CLUSTER_CA_FILE") ||
		!strings.Contains(out, "name: \"cluster-ca\"") {
		t.Errorf("iam-admin does not mount the cluster CAs")
	}
}

func TestPlatformLayerConflicts_FindsWhatWouldOverrideTheGeneratedValues(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(dir, "platform", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("values/application-admin.yaml", "replicaCount: 2\nkubeClusters:\n  tokenExpirationSeconds: 600\n")
	write("values/iam-admin.yaml", "clusterCA: {}\n")
	if err := PlatformLayerConflicts(dir, kubeReleases(t), true); err != nil {
		t.Fatalf("settings that override nothing are refused: %v", err)
	}

	write("values/project-admin.yaml", "clusters: []\n")
	write("bootstrap/config-admin.yaml", "kubeClusters:\n  tokenClusterIDs: [w9]\n")
	write("values/iam-admin.yaml", "clusterCA:\n  configMapName: mine\n")

	write("values/orchestrator.yaml", "config:\n  egressPortLimits: []\n")

	err := PlatformLayerConflicts(dir, kubeReleases(t), true)
	if separate := PlatformLayerConflicts(dir, kubeReleases(t), false); strings.Contains(separate.Error(), "orchestrator") {
		t.Errorf("a Platform without an orchestrator: %v", separate)
	}

	for _, want := range []string{"project-admin.yaml: clusters", "config-admin.yaml: kubeClusters.tokenClusterIDs", "clusterCA.configMapName",
		"orchestrator.yaml: config.egressPortLimits"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
}

func TestWritePlatformGenerated_ReplacesTheLayer(t *testing.T) {
	dir := t.TempDir()
	if err := WritePlatformGenerated(dir, map[string][]byte{"old": []byte("a: 1\n")}); err != nil {
		t.Fatal(err)
	}

	if err := WritePlatformGenerated(dir, map[string][]byte{"project-admin": []byte("a: 2\n")}); err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(PlatformGeneratedDir(dir))
	if err != nil || len(entries) != 1 || entries[0].Name() != "project-admin.yaml" {
		t.Errorf("entries = %v, %v", entries, err)
	}
}

func tokenIDsOf(t *testing.T, wiring PlatformWiring, release string) []string {
	t.Helper()
	var values kubeClustersValues
	if err := yaml.Unmarshal(wiring.Files[release], &values); err != nil {
		t.Fatalf("parse %s: %v", release, err)
	}
	return values.KubeClusters.TokenClusterIDs
}

func TestRenderPlatform_ReservedIDsKeepTheTokenListStable(t *testing.T) {
	// Arrange
	in := platformInput(t, true)
	in.ReservedIDs = []string{"w9", "w3", "w4"}
	release := in.KubeReleases[0]

	// Act
	reserved := tokenIDsOf(t, mustRenderPlatform(t, in), release)
	in.ReservedIDs = []string{"w9", "w4"}
	in.Inventory.Clusters["w4"] = connection(t, "w4")
	in.Registered = append(in.Registered, &projectv1.ClusterInfo{ClusterId: "w4", Arch: "arm64", State: "STANDBY",
		ApiServerUrl: "https://api-w4.test:6443", OidcIssuer: "https://w4.issuer.test",
		JwksUrl: "https://api-w4.test:6443/openid/v1/jwks"})
	joined := tokenIDsOf(t, mustRenderPlatform(t, in), release)

	// Assert
	want := []string{"default", "w2", "w3", "w4", "w9"}
	if !slices.Equal(reserved, want) || !slices.Equal(joined, want) {
		t.Errorf("tokenClusterIDs reserved = %v, joined = %v, want both %v", reserved, joined, want)
	}
}

func TestRenderPlatform_ReservedIDsMustBeValid(t *testing.T) {
	in := platformInput(t, true)
	in.ReservedIDs = []string{"Not Valid"}
	if _, err := RenderPlatform(in); err == nil {
		t.Error("an invalid reserved ID was accepted")
	}
}

// podTemplates returns the Pod templates of a rendered release by workload
// name: what Kubernetes rolls out again when it differs.
func podTemplates(t *testing.T, manifest string) map[string]string {
	t.Helper()
	templates := map[string]string{}
	decoder := yaml.NewDecoder(strings.NewReader(manifest))
	for {
		var doc struct {
			Kind     string `yaml:"kind"`
			Metadata struct {
				Name string `yaml:"name"`
			} `yaml:"metadata"`
			Spec struct {
				Template yaml.Node `yaml:"template"`
			} `yaml:"spec"`
		}
		if err := decoder.Decode(&doc); errors.Is(err, io.EOF) {
			return templates
		} else if err != nil {
			t.Fatalf("decode the manifest: %v", err)
		}
		if doc.Kind != "Deployment" && doc.Kind != "StatefulSet" {
			continue
		}
		raw, err := yaml.Marshal(&doc.Spec.Template)
		if err != nil {
			t.Fatal(err)
		}
		templates[doc.Kind+"/"+doc.Metadata.Name] = string(raw)
	}
}

// The flag's purpose: joining a cluster that was reserved rolls no Pod of the
// releases that hold the clusters. This renders the charts only.
func TestRenderPlatform_JoiningAReservedClusterKeepsThePodTemplates(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}
	// Arrange
	in := platformInput(t, true)
	in.ReservedIDs = []string{"w4"}
	before := mustRenderPlatform(t, in)
	in.Inventory.Clusters["w4"] = connection(t, "w4")
	in.Registered = append(in.Registered, &projectv1.ClusterInfo{ClusterId: "w4", Arch: "arm64", State: "STANDBY",
		ApiServerUrl: "https://api-w4.test:6443", OidcIssuer: "https://w4.issuer.test",
		JwksUrl: "https://api-w4.test:6443/openid/v1/jwks"})

	// Act
	after := mustRenderPlatform(t, in)

	// Assert
	for _, release := range PlatformReleases(in.KubeReleases) {
		was := podTemplates(t, helmTemplate(t, release, before.Files[release]))
		is := podTemplates(t, helmTemplate(t, release, after.Files[release]))
		if len(was) == 0 {
			t.Errorf("%s renders no workload", release)
		}
		if !maps.Equal(was, is) {
			t.Errorf("%s: joining the reserved cluster changed the Pod template", release)
		}
	}
}
