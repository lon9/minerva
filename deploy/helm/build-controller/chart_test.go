// Package buildcontrollerchart holds the Helm chart that deploys the
// build-controller into a workload cluster (ADR-0097: controllers run inside
// each workload cluster) and a test that guards its required wiring, its
// all-or-nothing optional integrations.
package buildcontrollerchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/deploy/helm/internal/caassert"
)

// minimalSets are the values the chart refuses to render without. The
// build-controller has no defaults for them (a wrong image would run
// unreviewed code inside tenant builds), so neither does the chart.
var minimalSets = map[string]string{
	"image.repository":          "registry.example/minerva/build-controller",
	"image.tag":                 "v0.0.1",
	"config.registryHost":       "registry.example:5000",
	"config.buildkitImage":      "moby/buildkit:rootless",
	"config.buildpacksImage":    "buildpacksio/lifecycle:0.20",
	"config.buildpacksRunImage": "index.docker.io/paketobuildpacks/run-jammy-base:latest",
	"config.gitImage":           "alpine/git:v2.56.1",
	"config.pushImage":          "gcr.io/go-containerregistry/crane:debug",
}

var registryTokenSets = map[string]string{
	"config.registryToken.url":                  "https://registry.example/token",
	"config.registryToken.service":              "registry",
	"config.registryToken.clientID":             "build-controller",
	"config.registryToken.clientSecretRef.name": "build-controller-registry",
	"config.registryToken.clientSecretRef.key":  "client-secret",
}

var tuningSets = map[string]string{
	"config.podRequests.cpu":        "500m",
	"config.podLimits.memory":       "4Gi",
	"config.allowedImageRegistries": "{index.docker.io}",
	"config.concurrencyPerEnv":      "2",
	"config.concurrencyGlobal":      "20",
	"config.timeoutDefault":         "30m",
	"config.timeoutMax":             "1h",
	"config.unreferencedTTL":        "168h",
}

var hydraSets = map[string]string{
	"hydra.tokenURL":             "https://platform.example/oauth2/token",
	"hydra.clientID":             "build-controller-c1",
	"hydra.clientSecretRef.name": "build-controller-hydra",
	"hydra.clientSecretRef.key":  "client-secret",
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Rules    []any `yaml:"rules"`
	Subjects []struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"subjects"`
	Spec struct {
		Replicas *int `yaml:"replicas"`
		Template struct {
			Spec struct {
				ServiceAccountName string `yaml:"serviceAccountName"`
				SecurityContext    struct {
					RunAsNonRoot *bool `yaml:"runAsNonRoot"`
				} `yaml:"securityContext"`
				Containers []struct {
					Image string `yaml:"image"`
					Env   []struct {
						Name      string `yaml:"name"`
						Value     string `yaml:"value"`
						ValueFrom *struct {
							SecretKeyRef *struct {
								Name string `yaml:"name"`
								Key  string `yaml:"key"`
							} `yaml:"secretKeyRef"`
						} `yaml:"valueFrom"`
					} `yaml:"env"`
					SecurityContext struct {
						AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
					} `yaml:"securityContext"`
				} `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

// merge returns a new map holding every given set; later sets win.
func merge(sets ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, s := range sets {
		for k, v := range s {
			out[k] = v
		}
	}
	return out
}

// without returns a copy of set minus the named keys.
func without(set map[string]string, keys ...string) map[string]string {
	out := merge(set)
	for _, k := range keys {
		delete(out, k)
	}
	return out
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "build-controller", ".", "--namespace", "paas-system"}
	for k, v := range sets {
		args = append(args, "--set", k+"="+v)
	}
	cmd := exec.Command("helm", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stderr.String(), err
	}
	return stdout.String(), nil
}

func render(t *testing.T, sets map[string]string) []k8sObject {
	t.Helper()
	out, err := helmTemplate(sets)
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	var objs []k8sObject
	for _, doc := range strings.Split(out, "\n---") {
		if strings.TrimSpace(doc) == "" {
			continue
		}
		var o k8sObject
		if err := yaml.Unmarshal([]byte(doc), &o); err != nil {
			t.Fatalf("unmarshal %q: %v", doc, err)
		}
		if o.Kind != "" {
			objs = append(objs, o)
		}
	}
	return objs
}

func find(t *testing.T, objs []k8sObject, kind string) k8sObject {
	t.Helper()
	for _, o := range objs {
		if o.Kind == kind {
			return o
		}
	}
	t.Fatalf("no %s rendered", kind)
	return k8sObject{}
}

func envMap(o k8sObject) map[string]string {
	env := map[string]string{}
	for _, e := range o.Spec.Template.Spec.Containers[0].Env {
		env[e.Name] = e.Value
	}
	return env
}

func secretRefs(o k8sObject) map[string]string {
	refs := map[string]string{}
	for _, e := range o.Spec.Template.Spec.Containers[0].Env {
		if e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
			refs[e.Name] = e.ValueFrom.SecretKeyRef.Name + "/" + e.ValueFrom.SecretKeyRef.Key
		}
	}
	return refs
}

func TestRendersRequiredConfigAsEnvironment(t *testing.T) {
	// Arrange / Act
	env := envMap(find(t, render(t, minimalSets), "Deployment"))

	// Assert
	want := map[string]string{
		"BUILD_CONTROLLER_REGISTRY_HOST":        "registry.example:5000",
		"BUILD_CONTROLLER_BUILDKIT_IMAGE":       "moby/buildkit:rootless",
		"BUILD_CONTROLLER_BUILDPACKS_IMAGE":     "buildpacksio/lifecycle:0.20",
		"BUILD_CONTROLLER_BUILDPACKS_RUN_IMAGE": "index.docker.io/paketobuildpacks/run-jammy-base:latest",
		"BUILD_CONTROLLER_GIT_IMAGE":            "alpine/git:v2.56.1",
		"BUILD_CONTROLLER_PUSH_IMAGE":           "gcr.io/go-containerregistry/crane:debug",
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("env %s = %q, want %q", k, env[k], v)
		}
	}
	for _, optional := range []string{
		"BUILD_CONTROLLER_REGISTRY_TOKEN_URL", "BUILD_CONTROLLER_REGISTRY_ADMIN_ADDR",
		"BUILD_CONTROLLER_STORAGE_PLATFORM_ADMIN_ADDR", "PLATFORM_ALLOWED_IMAGE_REGISTRIES",
		"BUILD_CONTROLLER_POD_REQUESTS", "BUILD_CONTROLLER_UNREFERENCED_TTL",
	} {
		if _, ok := env[optional]; ok {
			t.Errorf("%s must be absent unless configured", optional)
		}
	}
}

func TestFailsWithoutEachRequiredValue(t *testing.T) {
	for key := range minimalSets {
		t.Run(key, func(t *testing.T) {
			// Arrange
			sets := without(minimalSets, key)

			// Act
			out, err := helmTemplate(sets)

			// Assert
			if err == nil {
				t.Fatalf("rendered without %s; the build-controller refuses to start with no default, so the chart must fail first", key)
			}
			if !strings.Contains(out, "required") {
				t.Errorf("error does not explain the missing value: %s", out)
			}
		})
	}
}

func TestRendersOptionalTuningAndRegistryToken(t *testing.T) {
	// Arrange / Act
	dep := find(t, render(t, merge(minimalSets, tuningSets, registryTokenSets)), "Deployment")
	env := envMap(dep)

	// Assert
	want := map[string]string{
		"BUILD_CONTROLLER_POD_REQUESTS":           "cpu=500m",
		"BUILD_CONTROLLER_POD_LIMITS":             "memory=4Gi",
		"PLATFORM_ALLOWED_IMAGE_REGISTRIES":       "index.docker.io",
		"BUILD_CONTROLLER_CONCURRENCY_PER_ENV":    "2",
		"BUILD_CONTROLLER_CONCURRENCY_GLOBAL":     "20",
		"BUILD_CONTROLLER_TIMEOUT_DEFAULT":        "30m",
		"BUILD_CONTROLLER_TIMEOUT_MAX":            "1h",
		"BUILD_CONTROLLER_UNREFERENCED_TTL":       "168h",
		"BUILD_CONTROLLER_REGISTRY_TOKEN_URL":     "https://registry.example/token",
		"BUILD_CONTROLLER_REGISTRY_TOKEN_SERVICE": "registry",
		"BUILD_CONTROLLER_REGISTRY_CLIENT_ID":     "build-controller",
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("env %s = %q, want %q", k, env[k], v)
		}
	}
	if got := secretRefs(dep)["BUILD_CONTROLLER_REGISTRY_CLIENT_SECRET"]; got != "build-controller-registry/client-secret" {
		t.Errorf("registry client secret must come from a secretKeyRef, got %q", got)
	}
}

func TestRegistryTokenIsAllOrNothing(t *testing.T) {
	for key := range registryTokenSets {
		t.Run(key, func(t *testing.T) {
			// Arrange
			sets := merge(minimalSets, without(registryTokenSets, key))

			// Act
			_, err := helmTemplate(sets)

			// Assert
			if err == nil {
				t.Errorf("rendered with registryToken lacking %s; the controller rejects a partial setting at startup", key)
			}
		})
	}
}

func TestTagCleanupRequiresHydraClient(t *testing.T) {
	// Arrange
	base := merge(minimalSets, map[string]string{"tagCleanup.registryAdminAddr": "platform.example:443"})

	// Act
	_, errWithout := helmTemplate(base)
	dep := find(t, render(t, merge(base, hydraSets)), "Deployment")
	env := envMap(dep)

	// Assert
	if errWithout == nil {
		t.Error("rendered tag cleanup without a Hydra client; the controller would refuse to start")
	}
	if env["BUILD_CONTROLLER_REGISTRY_ADMIN_ADDR"] != "platform.example:443" {
		t.Errorf("registry admin addr = %q", env["BUILD_CONTROLLER_REGISTRY_ADMIN_ADDR"])
	}
	if env["BUILD_CONTROLLER_HYDRA_TOKEN_URL"] != "https://platform.example/oauth2/token" || env["BUILD_CONTROLLER_HYDRA_CLIENT_ID"] != "build-controller-c1" {
		t.Errorf("hydra env = %q / %q", env["BUILD_CONTROLLER_HYDRA_TOKEN_URL"], env["BUILD_CONTROLLER_HYDRA_CLIENT_ID"])
	}
	if got := secretRefs(dep)["BUILD_CONTROLLER_HYDRA_CLIENT_SECRET"]; got != "build-controller-hydra/client-secret" {
		t.Errorf("hydra secret must come from a secretKeyRef, got %q", got)
	}
}

func TestLogArchiveRequiresEndpointsAndHydraClient(t *testing.T) {
	// Arrange
	partial := merge(minimalSets, hydraSets, map[string]string{"logArchive.storagePlatformAdminAddr": "platform.example:443"})
	full := merge(partial, map[string]string{"logArchive.s3Endpoint": "http://seaweedfs-s3.seaweedfs:8333"})

	// Act
	_, errPartial := helmTemplate(partial)
	env := envMap(find(t, render(t, full), "Deployment"))

	// Assert
	if errPartial == nil {
		t.Error("rendered log archive without the S3 endpoint; the controller rejects a partial setting")
	}
	if env["BUILD_CONTROLLER_STORAGE_PLATFORM_ADMIN_ADDR"] != "platform.example:443" ||
		env["BUILD_CONTROLLER_LOGS_S3_ENDPOINT"] != "http://seaweedfs-s3.seaweedfs:8333" {
		t.Errorf("log archive env not rendered: %v", env)
	}
}

func TestRunsAsSingleNonRootReplicaWithServiceAccount(t *testing.T) {
	// Arrange / Act
	dep := find(t, render(t, minimalSets), "Deployment")
	spec := dep.Spec.Template.Spec

	// Assert
	if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 1 {
		t.Errorf("replicas = %v, want the default 1", dep.Spec.Replicas)
	}
	if spec.ServiceAccountName != "build-controller" {
		t.Errorf("serviceAccountName = %q, want build-controller", spec.ServiceAccountName)
	}
	if spec.SecurityContext.RunAsNonRoot == nil || !*spec.SecurityContext.RunAsNonRoot {
		t.Error("pod must set runAsNonRoot")
	}
	c := spec.Containers[0]
	if c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
		t.Error("container must disable privilege escalation")
	}
	if c.Image != "registry.example/minerva/build-controller:v0.0.1" {
		t.Errorf("image = %q", c.Image)
	}
}

func TestNotificationRequiresHydraClientAndRendersWorkerAddr(t *testing.T) {
	// Arrange
	base := merge(minimalSets, map[string]string{"notification.workerAddr": "platform.example:443"})

	// Act
	_, errWithout := helmTemplate(base)
	env := envMap(find(t, render(t, merge(base, hydraSets)), "Deployment"))
	off := envMap(find(t, render(t, minimalSets), "Deployment"))

	// Assert
	if errWithout == nil {
		t.Error("rendered notifications without a Hydra client; the controller would refuse to start")
	}
	if env["BUILD_CONTROLLER_NOTIFICATION_WORKER_ADDR"] != "platform.example:443" {
		t.Errorf("worker addr = %q", env["BUILD_CONTROLLER_NOTIFICATION_WORKER_ADDR"])
	}
	if env["BUILD_CONTROLLER_HYDRA_CLIENT_ID"] != "build-controller-c1" {
		t.Errorf("hydra client id = %q; notifications must reuse the Build Service client", env["BUILD_CONTROLLER_HYDRA_CLIENT_ID"])
	}
	if _, ok := off["BUILD_CONTROLLER_NOTIFICATION_WORKER_ADDR"]; ok {
		t.Error("notification env must be absent when workerAddr is unset")
	}
}

func TestNotificationSourceServiceIsRenderedOnlyWhenSet(t *testing.T) {
	// Arrange
	base := merge(minimalSets, hydraSets, map[string]string{"notification.workerAddr": "platform.example:443"})

	// Act
	def := envMap(find(t, render(t, base), "Deployment"))
	set := envMap(find(t, render(t, merge(base, map[string]string{"notification.sourceService": "build-c1"})), "Deployment"))

	// Assert
	if _, ok := def["BUILD_CONTROLLER_NOTIFICATION_SOURCE_SERVICE"]; ok {
		t.Error("source service must be omitted so the controller's default (build) applies")
	}
	if set["BUILD_CONTROLLER_NOTIFICATION_SOURCE_SERVICE"] != "build-c1" {
		t.Errorf("source service = %q", set["BUILD_CONTROLLER_NOTIFICATION_SOURCE_SERVICE"])
	}
}

func TestRendersFunctionBuildpacksOnlyWhenConfigured(t *testing.T) {
	// Arrange
	sets := map[string]string{}
	for k, v := range minimalSets {
		sets[k] = v
	}
	sets["config.functionBuildpacks.image"] = "gcr.io/buildpacks/builder:google-22"
	sets["config.functionBuildpacks.runImage"] = "gcr.io/buildpacks/google-22/run:latest"
	sets["config.functionBuildpacks.uid"] = "33"
	sets["config.functionBuildpacks.gid"] = "33"

	// Act
	env := envMap(find(t, render(t, sets), "Deployment"))
	unset := envMap(find(t, render(t, minimalSets), "Deployment"))

	// Assert
	want := map[string]string{
		"BUILD_CONTROLLER_FUNCTION_BUILDPACKS_IMAGE":     "gcr.io/buildpacks/builder:google-22",
		"BUILD_CONTROLLER_FUNCTION_BUILDPACKS_RUN_IMAGE": "gcr.io/buildpacks/google-22/run:latest",
		"BUILD_CONTROLLER_FUNCTION_BUILDPACKS_UID":       "33",
		"BUILD_CONTROLLER_FUNCTION_BUILDPACKS_GID":       "33",
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("env %s = %q, want %q", k, env[k], v)
		}
		if _, ok := unset[k]; ok {
			t.Errorf("%s must be absent unless configured", k)
		}
	}
}

func TestRendersRegistryPlainHTTPOnlyWhenEnabled(t *testing.T) {
	// Act
	on := envMap(find(t, render(t, merge(minimalSets, map[string]string{"config.registryPlainHTTP": "true"})), "Deployment"))
	off := envMap(find(t, render(t, minimalSets), "Deployment"))

	// Assert
	if on["BUILD_CONTROLLER_REGISTRY_PLAIN_HTTP"] != "true" {
		t.Errorf("BUILD_CONTROLLER_REGISTRY_PLAIN_HTTP = %q, want true", on["BUILD_CONTROLLER_REGISTRY_PLAIN_HTTP"])
	}
	if _, ok := off["BUILD_CONTROLLER_REGISTRY_PLAIN_HTTP"]; ok {
		t.Error("BUILD_CONTROLLER_REGISTRY_PLAIN_HTTP must be absent unless enabled")
	}
}

// A Build of a github-app GitCredential mints its installation token through
// Application Service's ApplicationPlatformService (ADR-0121), so the address
// turns on the Hydra client the controller already needs for that call.
func TestGitHubAppRequiresHydraClientAndRendersTheApplicationPlatformAddr(t *testing.T) {
	// Arrange
	base := merge(minimalSets, map[string]string{"githubApp.applicationPlatformAddr": "platform.example:8001"})

	// Act
	_, errWithout := helmTemplate(base)
	env := envMap(find(t, render(t, merge(base, hydraSets)), "Deployment"))

	// Assert
	if errWithout == nil {
		t.Error("rendered the GitHub App token address without a Hydra client; the controller would refuse to start")
	}
	if env["BUILD_CONTROLLER_APPLICATION_PLATFORM_ADDR"] != "platform.example:8001" {
		t.Errorf("application platform addr = %q", env["BUILD_CONTROLLER_APPLICATION_PLATFORM_ADDR"])
	}
	if env["BUILD_CONTROLLER_HYDRA_TOKEN_URL"] == "" {
		t.Error("hydra env missing")
	}
}

func TestGitHubAppIsOffByDefault(t *testing.T) {
	env := envMap(find(t, render(t, minimalSets), "Deployment"))
	if _, ok := env["BUILD_CONTROLLER_APPLICATION_PLATFORM_ADDR"]; ok {
		t.Error("BUILD_CONTROLLER_APPLICATION_PLATFORM_ADDR rendered without githubApp.applicationPlatformAddr")
	}
}

func TestReconcileConcurrencyReachesTheProcessOnlyWhenSet(t *testing.T) {
	// Arrange
	off := envMap(find(t, render(t, minimalSets), "Deployment"))
	sets := merge(minimalSets)
	sets["reconcileConcurrency.all"] = "4"
	sets["reconcileConcurrency.build"] = "8"

	// Act
	on := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	if _, ok := off["RECONCILE_CONCURRENCY"]; ok {
		t.Error("RECONCILE_CONCURRENCY must be absent when reconcileConcurrency is unset")
	}
	if on["RECONCILE_CONCURRENCY"] != "4" {
		t.Errorf("RECONCILE_CONCURRENCY = %q, want 4", on["RECONCILE_CONCURRENCY"])
	}
	if on["RECONCILE_CONCURRENCY_BUILD"] != "8" {
		t.Errorf("RECONCILE_CONCURRENCY_BUILD = %q, want 8", on["RECONCILE_CONCURRENCY_BUILD"])
	}
}

func TestRendersArm64WithoutBuildpacks(t *testing.T) {
	// Arrange: an arm64 cluster configures no Buildpacks images at all, and a
	// shared values file may still carry the function builder.
	sets := merge(minimalSets, map[string]string{
		"config.arch":                        "arm64",
		"config.buildpacksImage":             "",
		"config.buildpacksRunImage":          "",
		"config.functionBuildpacks.image":    "gcr.io/buildpacks/builder:google-22",
		"config.functionBuildpacks.runImage": "gcr.io/buildpacks/google-22/run:latest",
		"config.functionBuildpacks.uid":      "33",
		"config.functionBuildpacks.gid":      "33",
	})

	// Act
	env := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	if env["BUILD_CONTROLLER_ARCH"] != "arm64" {
		t.Errorf("BUILD_CONTROLLER_ARCH = %q", env["BUILD_CONTROLLER_ARCH"])
	}
	for k := range env {
		if strings.Contains(k, "BUILDPACKS") {
			t.Errorf("%s must be absent on arm64", k)
		}
	}
}

func TestRendersAmd64AsTheDefaultArch(t *testing.T) {
	env := envMap(find(t, render(t, minimalSets), "Deployment"))

	if env["BUILD_CONTROLLER_ARCH"] != "amd64" {
		t.Errorf("BUILD_CONTROLLER_ARCH = %q, want amd64", env["BUILD_CONTROLLER_ARCH"])
	}
}

func TestTheCABundleIsMountedOnlyWhenItsConfigMapIsNamed(t *testing.T) {
	// Arrange
	named := merge(minimalSets)
	named["platformCA.configMapName"] = "installation-ca"

	// Act
	without, withoutErr := helmTemplate(merge(minimalSets))
	with, withErr := helmTemplate(named)

	// Assert
	if withoutErr != nil || withErr != nil {
		t.Fatalf("helm template: %v / %v", withoutErr, withErr)
	}
	caassert.Absent(t, without, "BUILD_CONTROLLER_PLATFORM_CA_FILE")
	caassert.Mounted(t, with, "BUILD_CONTROLLER_PLATFORM_CA_FILE", "installation-ca")
}

func TestNetworkPolicyLeavesTheMetricsToPrometheus(t *testing.T) {
	out, err := helmTemplate(merge(minimalSets, map[string]string{"networkPolicy.prometheusNamespace": "monitoring"}))
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, want := range []string{"kind: NetworkPolicy", `kubernetes.io/metadata.name: "monitoring"`, "- port: metrics"} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart lacks %q", want)
		}
	}
}
