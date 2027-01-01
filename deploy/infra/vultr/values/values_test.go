// Package values guards the shared Helm values of the Vultr test environment: the dev stack's
// values (the base) plus the overlays in this directory, rendered with the per-cluster layer of
// wire/lib.sh. Every release of both cluster kinds is rendered with `helm template`.
package values

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/lon9/minerva/deploy/helmfile"
)

const (
	testDomain   = "mc.example.com"
	testRegistry = "registry.test/minerva"
	testTag      = "v-test"
	stackValues  = "../../../dev/cluster/stack-values"
)

// renderLayers writes the values of every layer for one installation and returns its directory:
// base/, shared/ and cluster/<id>/.
func renderLayers(t *testing.T) string {
	t.Helper()
	openInputs(t)
	out := t.TempDir()
	script := `set -euo pipefail
. ../wire/lib.sh
mc_render_shared "$1" ` + testDomain + ` ` + testRegistry + ` ` + testTag + `
mc_render_cluster platform "$1/cluster/platform" ` + testDomain + ` amd64 w1=amd64=https://issuer-w1 w2=arm64=https://issuer-w2
MC_EGRESS_PORT_LIMITS=$(mc_egress_port_limits 203.0.113.1 203.0.113.2) mc_render_cluster w1 "$1/cluster/w1" ` + testDomain + ` amd64`
	if msg, err := exec.Command("bash", "-c", script, "bash", out).CombinedOutput(); err != nil {
		t.Fatalf("render the values: %v\n%s", err, msg)
	}
	return out
}

// openInputs reads what the bash child reads: the test cache only tracks files the test process
// opens, so without this an edited overlay would be served a stale "ok". (Chart templates are not
// tracked; use -count=1 after editing one.)
func openInputs(t *testing.T) {
	t.Helper()
	for _, pattern := range []string{"../wire/lib.sh", "*.yaml", stackValues + "/*.yaml", stackValues + "/*.tsv"} {
		files, err := filepath.Glob(pattern)
		if err != nil || len(files) == 0 {
			t.Fatalf("no input matches %s (%v)", pattern, err)
		}
		for _, f := range files {
			if _, err := os.ReadFile(f); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func releasesOf(t *testing.T, manifest string) []helmfile.Release {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(stackValues, manifest))
	if err != nil {
		t.Fatal(err)
	}
	releases, err := helmfile.ParseManifest(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	return releases
}

func template(t *testing.T, layers, cluster string, r helmfile.Release) (string, error) {
	t.Helper()
	args := []string{"template", r.Name, filepath.Join("../../../helm", r.Chart), "-n", r.Namespace}
	// The order of the generated helmfiles (deploy/helmfile): every layer's _global.yaml, then the
	// release's own files.
	for _, name := range []string{"_global", r.Name} {
		own := filepath.Join("cluster", cluster)
		for _, dir := range []string{"base", "shared", filepath.Join(own, "generated"), own} {
			file := filepath.Join(layers, dir, name+".yaml")
			if _, err := os.Stat(file); err == nil {
				args = append(args, "-f", file)
			}
		}
	}
	out, err := exec.Command("helm", args...).CombinedOutput()
	return string(out), err
}

// kindOnly are values that only mean something on the Kind dev stack (or in the repository's
// example names). One in a rendered manifest is a broken installation.
var kindOnly = map[string]*regexp.Regexp{
	"the dev tenant domain":              regexp.MustCompile(`localtest\.me`),
	"a dev cluster or registry name":     regexp.MustCompile(`minerva-dev`),
	"a host port-forward address":        regexp.MustCompile(`localhost:(8000|8001|4444|8443|5174)`),
	"Kind's Pod or Service range":        regexp.MustCompile(`10\.244\.|10\.96\.`),
	"Kind's StorageClass":                regexp.MustCompile(`storageClass(Name)?: "?standard"?\s`),
	"the in-cluster name as OIDC issuer": regexp.MustCompile(`https://hydra-public\.hydra\.svc`),
	"an example domain":                  regexp.MustCompile(`minerva\.example`),
	"unencrypted tenant NATS":            regexp.MustCompile(`nats://nats-tenant`),
	"unconfirmed etcd encryption":        regexp.MustCompile(`disabled-for-dev`),
	"an unrendered placeholder":          regexp.MustCompile(`__[A-Z][A-Z_]*__`),
	"an unreplaced image":                regexp.MustCompile(`image: "?ghcr\.io/minerva/|ghcr\.io/minerva/[a-z0-9-]+:`),
}

func TestEveryReleaseRendersWithoutAKindOnlyValue(t *testing.T) {
	layers := renderLayers(t)
	for cluster, manifest := range map[string]string{"platform": "releases-platform.tsv", "w1": "releases-workload.tsv"} {
		for _, r := range releasesOf(t, manifest) {
			t.Run(cluster+"/"+r.Name, func(t *testing.T) {
				t.Parallel()
				// Act
				out, err := template(t, layers, cluster, r)

				// Assert
				if err != nil {
					t.Fatalf("helm template: %v\n%s", err, out)
				}
				for what, pattern := range kindOnly {
					for line := range strings.Lines(out) {
						if trimmed := strings.TrimSpace(line); !strings.HasPrefix(trimmed, "#") && pattern.MatchString(line) {
							t.Errorf("%s survived: %s", what, trimmed)
							break
						}
					}
				}
			})
		}
	}
}

// An overlay for a release no cluster installs, or one that is not applied, would be dead weight
// that looks like configuration.
func TestEveryOverlayBelongsToAnInstalledRelease(t *testing.T) {
	var installed []string
	for _, manifest := range []string{"releases-platform.tsv", "releases-workload.tsv"} {
		for _, r := range releasesOf(t, manifest) {
			installed = append(installed, r.Name)
		}
	}
	files, err := filepath.Glob("*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no overlay found (%v)", err)
	}
	for _, f := range files {
		if name := strings.TrimSuffix(f, ".yaml"); !slices.Contains(installed, name) {
			t.Errorf("%s: no cluster installs a release called %s", f, name)
		}
	}
}

// The base is the dev stack's values: only our image names and their release tag are rewritten.
func TestBaseLayerRewritesOnlyOurImages(t *testing.T) {
	layers := renderLayers(t)
	raw, err := os.ReadFile(filepath.Join(layers, "base", "zot.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"repository: ghcr.io/project-zot/zot", "tag: v2.1.24", "repository: " + testRegistry + "/registry-s3-credentials", "tag: " + testTag} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("base/zot.yaml lacks %q:\n%s", want, raw)
		}
	}
}

// An image a release names but the documented push (`make images image-registry-s3-credentials`)
// does not publish would only show up as ImagePullBackOff on the running clusters.
func TestEveryImageTheInstallationNamesIsPushed(t *testing.T) {
	layers := renderLayers(t)
	makefile, err := os.ReadFile("../../../../mk/image.mk")
	if err != nil {
		t.Fatal(err)
	}
	services := regexp.MustCompile(`(?m)^IMAGE_SERVICES := (.+)$`).FindStringSubmatch(string(makefile))
	if services == nil {
		t.Fatal("mk/image.mk declares no IMAGE_SERVICES")
	}
	pushed := append(strings.Fields(services[1]), "web-console", "registry-s3-credentials")
	// Values name an image whole, or as a repository with the tag apart.
	ours := regexp.MustCompile(regexp.QuoteMeta(testRegistry) + `/([a-z0-9-]+)`)
	named := map[string]string{}
	for cluster, manifest := range map[string]string{"platform": "releases-platform.tsv", "w1": "releases-workload.tsv"} {
		for _, r := range releasesOf(t, manifest) {
			out, err := template(t, layers, cluster, r)
			if err != nil {
				t.Fatalf("helm template %s/%s: %v\n%s", cluster, r.Name, err, out)
			}
			for _, m := range ours.FindAllStringSubmatch(out, -1) {
				named[m[1]] = cluster + "/" + r.Name
			}
		}
	}
	if len(named) == 0 {
		t.Fatal("no release names any of our images: the pattern no longer matches")
	}
	for name, release := range named {
		if !slices.Contains(pushed, name) {
			t.Errorf("%s names %s, which the push does not publish", release, name)
		}
	}
	t.Logf("%d of %d pushed images are named by a release", len(named), len(pushed))
}

// Without the image, the orchestrator creates no CronJob for a scheduled Function and says nothing.
func TestTheWorkloadOrchestratorRunsSchedulesWithOurInvokerImage(t *testing.T) {
	layers := renderLayers(t)
	releases := releasesOf(t, "releases-workload.tsv")
	i := slices.IndexFunc(releases, func(r helmfile.Release) bool { return r.Name == "orchestrator" })
	if i < 0 {
		t.Fatal("the workload clusters install no orchestrator")
	}

	out, err := template(t, layers, "w1", releases[i])

	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	want := regexp.MustCompile(`name: PLATFORM_FUNCTION_INVOKER_IMAGE\s+value: "` + regexp.QuoteMeta(testRegistry+"/function-invoker:"+testTag) + `"`)
	if !want.MatchString(out) {
		t.Errorf("the orchestrator is not told to run %s/function-invoker:%s", testRegistry, testTag)
	}
}

// What a Kind-only pattern cannot show: the values that must name the installation's public names.
func TestPublicNamesReachTheReleasesThatPublishThem(t *testing.T) {
	layers := renderLayers(t)
	releases := map[string]helmfile.Release{}
	for _, r := range releasesOf(t, "releases-platform.tsv") {
		releases[r.Name] = r
	}
	tests := []struct {
		release string
		want    []string
	}{
		{"hydra", []string{"https://hydra." + testDomain + "/", "https://console." + testDomain + "/iam/login", "10.42.0.0/16"}},
		{"iam-admin", []string{"http://otel-collector.monitoring.svc.cluster.local:4317", "https://api." + testDomain, "https://console." + testDomain + "/iam/login/callback", "https://hydra." + testDomain + "/oauth2/token"}},
		{"project-admin", []string{"https://hydra." + testDomain + "/", "https://api-w1." + testDomain + ":6443"}},
		{"traefik", []string{"Host(`hydra." + testDomain + "`)", "Host(`registry." + testDomain + "`)", "Host(`s3." + testDomain + "`)"}},
		{"pubsub-admin", []string{"tls://nats." + testDomain + ":4222"}},
		{"build-admin", []string{"registry." + testDomain}},
		{"function", []string{"registry." + testDomain}},
		{"zot", []string{"https://registry." + testDomain + "/token"}},
		{"storage-cell", []string{"https://s3." + testDomain}},
		{"web-console", []string{"https://console." + testDomain + "/auth/callback"}},
	}
	for _, tt := range tests {
		t.Run(tt.release, func(t *testing.T) {
			// Act
			out, err := template(t, layers, "platform", releases[tt.release])

			// Assert
			if err != nil {
				t.Fatalf("helm template: %v\n%s", err, out)
			}
			for _, want := range tt.want {
				if !strings.Contains(out, want) {
					t.Errorf("the manifest lacks %q", want)
				}
			}
		})
	}
}

// Hydra's admin API must stay unreachable from outside: the added route names the public listener
// and only its paths.
func TestTheHydraRouteExposesOnlyThePublicListener(t *testing.T) {
	// Arrange
	layers := renderLayers(t)
	raw, err := os.ReadFile(filepath.Join(layers, "cluster", "platform", "traefik.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	// Assert (the settings, not the comments that explain them)
	var settings []string
	for line := range strings.Lines(string(raw)) {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			settings = append(settings, line)
		}
	}
	doc := strings.Join(settings, "")
	for _, banned := range []string{"4445", "hydra-admin", "PathPrefix(`/`)", "/admin"} {
		if strings.Contains(doc, banned) {
			t.Errorf("the Platform's Traefik values contain %q", banned)
		}
	}
}

// ADR-0131: a workload cluster's only trace exporter is its Traefik, which sends straight to the
// Platform's collector over mutual TLS. The base layer is the dev stack's, whose endpoint is an
// in-cluster collector a workload cluster does not have. The controllers export nothing
// (ADR-0099 section 3), so no workload release may name an OTLP endpoint of its own.
func TestOnlyTheWorkloadTraefikExportsTracesAndItDoesSoToThePlatform(t *testing.T) {
	layers := renderLayers(t)
	for _, r := range releasesOf(t, "releases-workload.tsv") {
		t.Run(r.Name, func(t *testing.T) {
			t.Parallel()
			// Act
			out, err := template(t, layers, "w1", r)

			// Assert
			if err != nil {
				t.Fatalf("helm template: %v\n%s", err, out)
			}
			if strings.Contains(out, "OTEL_EXPORTER_OTLP_ENDPOINT") {
				t.Error("this release exports traces, but a workload cluster has no collector (ADR-0099 section 3)")
			}
			if r.Name != "traefik" {
				return
			}
			for _, want := range []string{
				"--tracing.otlp.grpc.endpoint=otlp." + testDomain + ":8002",
				"--tracing.otlp.grpc.insecure=false",
				"--tracing.otlp.grpc.tls.ca=/etc/minerva/otlp-tls/ca.crt",
				"--tracing.otlp.grpc.tls.cert=/etc/minerva/otlp-tls/tls.crt",
				"--tracing.otlp.grpc.tls.key=/etc/minerva/otlp-tls/tls.key",
				"--tracing.resourceAttributes.minerva.cluster.id=w1",
				"secretName: otlp-client-tls",
				"name: minerva-traefik-dynamic",
				"mountPath: /etc/traefik/dynamic",
			} {
				if !strings.Contains(out, want) {
					t.Errorf("the rendered Traefik lacks %q", want)
				}
			}
		})
	}
}

// Traefik drops the whole default TLSStore when its defaultCertificate Secret is missing, the
// workload entryPoint's certificate with it, and then serves its built-in self-signed one. Only the
// workload clusters have the tenant wildcard, so the Platform must name no default certificate.
// (The other direction is harmless: a missing entry of `certificates` is skipped alone.)
func TestOnlyAClusterWithTheTenantWildcardNamesADefaultCertificate(t *testing.T) {
	layers := renderLayers(t)
	for cluster, manifest := range map[string]string{"platform": "releases-platform.tsv", "w1": "releases-workload.tsv"} {
		t.Run(cluster, func(t *testing.T) {
			// Arrange
			releases := releasesOf(t, manifest)
			i := slices.IndexFunc(releases, func(r helmfile.Release) bool { return r.Name == "traefik" })

			// Act
			out, err := template(t, layers, cluster, releases[i])

			// Assert
			if err != nil {
				t.Fatalf("helm template: %v\n%s", err, out)
			}
			store := ""
			for doc := range strings.SplitSeq(out, "\n---") {
				if strings.Contains(doc, "kind: TLSStore") {
					store = doc
				}
			}
			if !strings.Contains(store, "secretName: minerva-workload-mtls") {
				t.Fatalf("TLSStore does not list the workload entryPoint's certificate:\n%s", store)
			}
			named := strings.Contains(store, "defaultCertificate")
			if cluster == "platform" && named {
				t.Errorf("the Platform names a default certificate it does not have:\n%s", store)
			}
			if cluster == "w1" && !strings.Contains(store, "secretName: apps-wildcard-tls") {
				t.Errorf("the workload cluster lost its tenant wildcard:\n%s", store)
			}
		})
	}
}

// deploymentsOf returns the namespace/name of every Deployment the cluster's helmfile installs.
func deploymentsOf(t *testing.T, layers, cluster, manifest string) map[string]string {
	t.Helper()
	found := map[string]string{} // namespace/name -> rendered release
	for _, r := range releasesOf(t, manifest) {
		out, err := template(t, layers, cluster, r)
		if err != nil {
			t.Fatalf("%s: helm template: %v\n%s", r.Name, err, out)
		}
		for _, o := range decodeObjects(t, out) {
			if o["kind"] != "Deployment" {
				continue
			}
			namespace := text(o, "metadata", "namespace")
			if namespace == "" {
				namespace = r.Namespace
			}
			found[namespace+"/"+text(o, "metadata", "name")] = out
		}
	}
	return found
}

// A component left out of both release lists installs everywhere or nowhere without any Pod
// failing: function-trigger-dispatcher ran on the Platform only, so no PubSub trigger was served.
// These are the Deployments whose cluster the design fixes.
func TestEveryControllerRunsOnTheClusterItsDesignNames(t *testing.T) {
	layers := renderLayers(t)
	platform := deploymentsOf(t, layers, "platform", "releases-platform.tsv")
	workload := deploymentsOf(t, layers, "w1", "releases-workload.tsv")

	workloadOnly := []string{
		"paas-system/orchestrator", "build/build-controller", "paas-system/workload-auth",
		"routing/routing-controller", "database/database-backup-credentials", "flagger-system/flagger",
		"function/function-trigger-dispatcher",
	}
	for _, name := range workloadOnly {
		if _, ok := workload[name]; !ok {
			t.Errorf("%s is missing from the workload clusters", name)
		}
		if _, ok := platform[name]; ok {
			t.Errorf("%s is installed on the Platform, which runs no tenant workloads", name)
		}
	}
	platformOnly := []string{"function/function-admin", "pubsub/pubsub-admin", "iam/iam-admin", "storage/storage-controller"}
	for _, name := range platformOnly {
		if _, ok := platform[name]; !ok {
			t.Errorf("%s is missing from the Platform", name)
		}
		if _, ok := workload[name]; ok {
			t.Errorf("%s is installed on a workload cluster", name)
		}
	}
}

// The dispatcher is an ordinary client of the Platform (ADR-0110): PubSub's tenant API and Hydra
// over the workload entryPoint with the installation's private CA, and the tenant NATS through
// Traefik, which needs the TLS handshake first to read the SNI.
func TestTheWorkloadDispatcherReachesThePlatformOnItsWorkloadEntryPoint(t *testing.T) {
	layers := renderLayers(t)
	out, ok := deploymentsOf(t, layers, "w1", "releases-workload.tsv")["function/function-trigger-dispatcher"]
	if !ok {
		t.Fatal("no dispatcher on the workload cluster")
	}
	for name, value := range map[string]string{
		"FUNCTION_TRIGGER_DISPATCHER_PUBSUB_ADDR":      "workload." + testDomain + ":8002",
		"FUNCTION_TRIGGER_DISPATCHER_HYDRA_TOKEN_URL":  "https://hydra." + testDomain + ":8002/oauth2/token",
		"FUNCTION_TRIGGER_DISPATCHER_PLATFORM_CA_FILE": "/etc/minerva/platform-ca/ca.crt",
		"FUNCTION_TRIGGER_DISPATCHER_NATS_TLS_FIRST":   "true",
	} {
		want := regexp.MustCompile(`name: ` + name + `\s+value: "?` + regexp.QuoteMeta(value) + `"?\s`)
		if !want.MatchString(out) {
			t.Errorf("%s is not %q", name, value)
		}
	}
	if !strings.Contains(out, `name: "platform-ca"`) {
		t.Error("the dispatcher does not mount the platform-ca ConfigMap")
	}
}

// function is installed on both kinds of cluster; the Platform's function-admin still exports to
// the Collector next to it.
func TestThePlatformFunctionAdminExportsTraces(t *testing.T) {
	layers := renderLayers(t)
	out, ok := deploymentsOf(t, layers, "platform", "releases-platform.tsv")["function/function-admin"]
	if !ok {
		t.Fatal("no function-admin on the Platform")
	}
	want := regexp.MustCompile(`name: OTEL_EXPORTER_OTLP_ENDPOINT\s+value: "?http://otel-collector\.monitoring\.svc\.cluster\.local:4317`)
	if !want.MatchString(out) {
		t.Error("function-admin has no OTLP endpoint")
	}
}

// The MCP adapter advertises its public URL to clients, so that name must be the one Traefik routes
// to it and one of the names tofu publishes with a certificate (variables.tf).
func TestMCPAdapterAdvertisesThePublicNameTraefikRoutes(t *testing.T) {
	layers := renderLayers(t)
	rendered := map[string]string{}
	for _, r := range releasesOf(t, "releases-platform.tsv") {
		if r.Name == "mcp-adapter" || r.Name == "traefik" {
			out, err := template(t, layers, "platform", r)
			if err != nil {
				t.Fatalf("helm template %s: %v\n%s", r.Name, err, out)
			}
			rendered[r.Name] = out
		}
	}
	for release, want := range map[string]string{"mcp-adapter": "https://mcp." + testDomain + "/", "traefik": "Host(`mcp." + testDomain + "`)"} {
		if !strings.Contains(rendered[release], want) {
			t.Errorf("%s does not contain %q", release, want)
		}
	}
	variables, err := os.ReadFile("../variables.tf")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"platform_public_names", "platform_tls_names"} {
		list := regexp.MustCompile(`(?s)variable "` + name + `" \{.*?default +=\s+\[([^\]]*)\]`).FindSubmatch(variables)
		if list == nil || !strings.Contains(string(list[1]), `"mcp"`) {
			t.Errorf("%s does not publish mcp", name)
		}
	}
}
