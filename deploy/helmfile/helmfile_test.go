package helmfile

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const repoRoot = "../.."

func TestParseManifestSkipsCommentsAndTheFeatureColumn(t *testing.T) {
	// Arrange
	raw := "# header\n\npostgres postgres postgres\ncloudnative-pg cloudnative-pg cnpg-system database\n"

	// Act
	got, err := ParseManifest(raw)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	want := []Release{{"postgres", "postgres", "postgres"}, {"cloudnative-pg", "cloudnative-pg", "cnpg-system"}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestParseManifestRejectsAShortRowAndAnEmptyManifest(t *testing.T) {
	for _, raw := range []string{"postgres postgres\n", "# only a comment\n"} {
		if _, err := ParseManifest(raw); err == nil {
			t.Errorf("ParseManifest(%q) succeeded, want an error", raw)
		}
	}
}

type helmfileDoc struct {
	Releases []struct {
		Wait  *bool `yaml:"wait"`
		Hooks []struct {
			Events  []string `yaml:"events"`
			Command string   `yaml:"command"`
			Args    []string `yaml:"args"`
		} `yaml:"hooks"`
		Name      string   `yaml:"name"`
		Installed string   `yaml:"installed"`
		Namespace string   `yaml:"namespace"`
		Chart     string   `yaml:"chart"`
		Values    []string `yaml:"values"`
		Needs     []string `yaml:"needs"`
	} `yaml:"releases"`
}

// Two clusters of one kind need different values (cluster id, issuer, client certificates), so every
// release reads layered files, each directory chosen by an environment variable (helmfile templates
// only *.gotmpl files): an optional base, the shared values, what `clusters join` generates for this
// cluster, the operator's overrides for it, and what the post-install bootstrap learns (Hydra client
// ids). The overrides are above the generated layer, which `join` rewrites every time (ADR-0147).
func TestEveryReleaseReadsItsValuesLayersFromTheEnvironment(t *testing.T) {
	for _, target := range Targets {
		if !strings.HasSuffix(target.Output, ".gotmpl") {
			t.Errorf("%s: helmfile only templates *.gotmpl files, so the values paths would stay literal", target.Output)
		}
		for _, r := range loadDoc(t, target.Output).Releases {
			// Every layer's _global.yaml first, as `stack.sh` passes it before the release's own file.
			var want []string
			for _, name := range []string{"_global", r.Name} {
				want = append(want,
					`{{ env "MINERVA_BASE_VALUES_DIR" | default "values/base" }}/`+name+".yaml",
					`{{ env "MINERVA_VALUES_DIR" | default "values" }}/`+name+".yaml",
					`{{ env "MINERVA_GENERATED_VALUES_DIR" | default "values/generated" }}/`+name+".yaml",
					`{{ env "MINERVA_CLUSTER_VALUES_DIR" | default "values/cluster" }}/`+name+".yaml",
					`{{ env "MINERVA_BOOTSTRAP_VALUES_DIR" | default "values/bootstrap" }}/`+name+".yaml",
				)
			}
			if strings.Join(r.Values, "\n") != strings.Join(want, "\n") {
				t.Errorf("%s: release %s values = %q, want %q", target.Output, r.Name, r.Values, want)
			}
		}
	}
}

// These become Ready only once the bootstrap has stored their Hydra client (stack.sh does not wait
// for them either), so a first install must not wait for them.
func TestReleasesThatNeedBootstrapCredentialsAreNotWaitedFor(t *testing.T) {
	for _, target := range Targets {
		for _, r := range loadDoc(t, target.Output).Releases {
			needsBootstrap := slices.Contains([]string{"zot", "build-controller", "database-backup-credentials"}, r.Name)
			if got := r.Wait != nil && !*r.Wait; got != needsBootstrap {
				t.Errorf("%s: release %s: wait disabled = %v, want %v", target.Output, r.Name, got, needsBootstrap)
			}
		}
	}
}

// helm --wait does not cover custom resources, and the releases after postgres run migrations
// against the CloudNativePG Cluster it declares.
func TestPostgresWaitsForItsClusterBeforeTheNextRelease(t *testing.T) {
	for _, target := range Targets {
		for _, r := range loadDoc(t, target.Output).Releases {
			if r.Name != "postgres" {
				continue
			}
			if len(r.Hooks) != 1 || !slices.Equal(r.Hooks[0].Events, []string{"postsync"}) || r.Hooks[0].Command != "kubectl" ||
				!slices.Contains(r.Hooks[0].Args, "cluster/postgres") || !slices.Contains(r.Hooks[0].Args, "--for=condition=Ready") {
				t.Errorf("%s: postgres hooks = %+v, want a postsync wait for cluster/postgres", target.Output, r.Hooks)
			}
		}
	}
}

func TestCommittedHelmfilesAreUpToDateWithTheirManifests(t *testing.T) {
	for _, target := range Targets {
		// Arrange
		want, err := target.Render(repoRoot)
		if err != nil {
			t.Fatal(err)
		}

		// Act
		got, err := os.ReadFile(target.Output)

		// Assert
		if err != nil {
			t.Fatalf("%s: %v (run `go run ./deploy/helmfile/gen`)", target.Output, err)
		}
		if string(got) != want {
			t.Errorf("%s is stale; run `go run ./deploy/helmfile/gen`", target.Output)
		}
	}
}

// A release that may be skipped (installed: false) cannot carry the order alone: the one after it
// needs the releases before it as well, back to one that is always there.
func TestEveryReleaseNeedsExactlyThePreviousOneSoTheOrderIsDeclared(t *testing.T) {
	for _, target := range Targets {
		doc := loadDoc(t, target.Output)
		for i, r := range doc.Releases {
			var want []string
			if i > 0 {
				for j := i - 1; j >= 0; j-- {
					p := doc.Releases[j]
					want = append(want, p.Namespace+"/"+p.Name)
					if p.Installed == "" {
						break
					}
				}
			}
			if strings.Join(r.Needs, ",") != strings.Join(want, ",") {
				t.Errorf("%s: release %s needs %v, want %v", target.Output, r.Name, r.Needs, want)
			}
		}
	}
}

func TestEveryReleaseNamesAChartThatExists(t *testing.T) {
	for _, target := range Targets {
		for _, r := range loadDoc(t, target.Output).Releases {
			chart := filepath.Join("..", "helm", strings.TrimPrefix(r.Chart, "../helm/"))
			if _, err := os.Stat(filepath.Join(chart, "Chart.yaml")); err != nil {
				t.Errorf("%s: release %s: chart %s has no Chart.yaml", target.Output, r.Name, r.Chart)
			}
		}
	}
}

func TestPlatformHelmfileInstallsEveryReleaseTheWorkloadHelmfileDoes(t *testing.T) {
	// Arrange
	platform := map[string]bool{}
	for _, r := range loadDoc(t, "helmfile.yaml.gotmpl").Releases {
		platform[r.Name] = true
	}

	// Act / Assert
	for _, r := range loadDoc(t, "workload-cluster.yaml.gotmpl").Releases {
		if !platform[r.Name] {
			t.Errorf("workload-only release %s is missing from helmfile.yaml", r.Name)
		}
	}
}

// The Vultr test environment's Platform runs no tenant workloads (plan §7-3): its helmfile is the
// full stack minus the workload-only controllers. storage-controller reconciles Bucket resources in
// the Platform's own cluster, so paas-crds and workload-rbac stay.
func TestPlatformOnlyManifestIsTheStackWithoutTheWorkloadOnlyControllers(t *testing.T) {
	// Arrange
	excluded := map[string]bool{
		"flagger": true, "orchestrator": true, "build-controller": true,
		"routing-controller": true, "workload-auth": true, "database-backup-credentials": true,
	}
	var want []Release
	for _, r := range loadManifest(t, "releases.tsv") {
		if !excluded[r.Name] {
			want = append(want, r)
		}
	}

	// Act
	got := loadManifest(t, "releases-platform.tsv")

	// Assert: same rows, same order.
	if !slices.Equal(got, want) {
		t.Errorf("releases-platform.tsv = %+v\nwant %+v", got, want)
	}
}

func TestPlatformAndWorkloadManifestsTogetherCoverTheStack(t *testing.T) {
	// Arrange
	installed := map[Release]bool{}
	for _, file := range []string{"releases-platform.tsv", "releases-workload.tsv"} {
		for _, r := range loadManifest(t, file) {
			installed[r] = true
		}
	}

	// Act / Assert
	for _, r := range loadManifest(t, "releases.tsv") {
		if !installed[r] {
			t.Errorf("release %s is installed on neither the Platform nor a workload cluster", r.Name)
		}
	}
}

func TestAPlatformOnlyHelmfileIsGenerated(t *testing.T) {
	for _, target := range Targets {
		if target.Output == "platform-cluster.yaml.gotmpl" {
			if filepath.Base(target.Manifest) != "releases-platform.tsv" {
				t.Errorf("platform-cluster.yaml.gotmpl is generated from %s", target.Manifest)
			}
			return
		}
	}
	t.Error("no platform-cluster.yaml.gotmpl target")
}

func loadManifest(t *testing.T, file string) []Release {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot, "deploy/dev/cluster/stack-values", file))
	if err != nil {
		t.Fatal(err)
	}
	releases, err := ParseManifest(string(raw))
	if err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	return releases
}

func loadDoc(t *testing.T, file string) helmfileDoc {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%s: %v (run `go run ./deploy/helmfile/gen`)", file, err)
	}
	// helmfile needs `installed:` unquoted (a bool once templated), which is no YAML before that: keep
	// the template as the field's text.
	raw = installedTemplate.ReplaceAll(raw, []byte("${1}installed: '${2}'"))
	var doc helmfileDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	if len(doc.Releases) == 0 {
		t.Fatalf("%s lists no release", file)
	}
	return doc
}

var installedTemplate = regexp.MustCompile(`(?m)^(\s+)installed: (\{\{.*\}\})$`)

// Two choices leave a release out, and nothing else is optional. A dedicated NATS cluster (ADR-0150)
// takes the Tenant NATS, so the Platform must not install its own. Tracing is for investigations
// (ADR-0186): the single cluster installs its two releases only when asked to.
func TestOnlyTheTenantNATSAndTracingAreOptional(t *testing.T) {
	want := map[string]string{
		"platform-cluster.yaml.gotmpl nats-tenant": `{{ env "MINERVA_DEDICATED_NATS_CLUSTER" | empty }}`,
		"helmfile.yaml.gotmpl jaeger":              `{{ env "MINERVA_TRACING" | empty | not }}`,
		"helmfile.yaml.gotmpl otel-collector":      `{{ env "MINERVA_TRACING" | empty | not }}`,
	}
	for _, target := range Targets {
		for _, r := range loadDoc(t, target.Output).Releases {
			key := target.Output + " " + r.Name
			if r.Installed != want[key] {
				t.Errorf("%s: installed = %q, want %q", key, r.Installed, want[key])
			}
			delete(want, key)
		}
	}
	if len(want) != 0 {
		t.Errorf("not in any helmfile: %v", want)
	}
}

// The dedicated Storage and NATS clusters (deploy/infra/vultr) get a helmfile of their own. What
// comes before it (SeaweedFS with its Secret, Traefik with the routes and certificates) is wire.sh
// prereqs, as on the Platform.
func TestTheDedicatedDataClustersHaveTheirOwnHelmfiles(t *testing.T) {
	want := map[string][]string{
		"storage-cluster.yaml.gotmpl": {"monitoring/prometheus"},
		"nats-cluster.yaml.gotmpl":    {"nats-tenant/nats-tenant", "monitoring/prometheus"},
	}
	for file, releases := range want {
		var got []string
		for _, r := range loadDoc(t, file).Releases {
			got = append(got, r.Namespace+"/"+r.Name)
		}
		if !slices.Equal(got, releases) {
			t.Errorf("%s releases = %v, want %v", file, got, releases)
		}
	}
}
