// Package functionchart holds the Helm chart that deploys function-admin into
// the Platform cluster (ADR-0097) and the trigger dispatcher into the workload
// clusters (ADR-0110), and a test that guards its required wiring.
package functionchart

import (
	"bytes"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/deploy/helm/internal/tokenassert"
)

var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace":    "traefik",
	"admin.image.repository":            "registry.example/minerva/function-admin",
	"admin.image.tag":                   "v0.0.1",
	"admin.jwt.jwksURL":                 "https://platform.example.com/.well-known/jwks.json",
	"admin.jwt.issuer":                  "https://platform.example.com/",
	"admin.jwt.audience":                "minerva-gateway",
	"admin.config.iamPlatformAdminAddr": "http://iam-admin.paas-system:8090",
	"admin.config.projectAddr":          "https://platform.example.com",
	"admin.hydra.tokenURL":              "https://platform.example.com/oauth2/token",
	"admin.hydra.clientID":              "function-admin",
	"admin.hydra.clientSecretRef.name":  "function-admin-hydra",
	"admin.hydra.clientSecretRef.key":   "client-secret",
}

type container struct {
	Image string `yaml:"image"`
	Ports []struct {
		Name          string `yaml:"name"`
		ContainerPort int    `yaml:"containerPort"`
	} `yaml:"ports"`
	Env []struct {
		Name      string `yaml:"name"`
		Value     string `yaml:"value"`
		ValueFrom *struct {
			SecretKeyRef *struct {
				Name string `yaml:"name"`
				Key  string `yaml:"key"`
			} `yaml:"secretKeyRef"`
		} `yaml:"valueFrom"`
	} `yaml:"env"`
	VolumeMounts []struct {
		MountPath string `yaml:"mountPath"`
		ReadOnly  bool   `yaml:"readOnly"`
	} `yaml:"volumeMounts"`
	SecurityContext struct {
		AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
		ReadOnlyRootFilesystem   *bool `yaml:"readOnlyRootFilesystem"`
	} `yaml:"securityContext"`
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Rules []any `yaml:"rules"`
	Spec  struct {
		Replicas int `yaml:"replicas"`
		Ports    []struct {
			Name string `yaml:"name"`
			Port int    `yaml:"port"`
		} `yaml:"ports"`
		Template struct {
			Metadata struct {
				Annotations map[string]string `yaml:"annotations"`
			} `yaml:"metadata"`
			Spec struct {
				ServiceAccountName           string `yaml:"serviceAccountName"`
				AutomountServiceAccountToken *bool  `yaml:"automountServiceAccountToken"`
				SecurityContext              struct {
					RunAsNonRoot *bool `yaml:"runAsNonRoot"`
				} `yaml:"securityContext"`
				Containers []container `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "function", ".", "--namespace", "paas-system"}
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

func baseSets() map[string]string {
	out := make(map[string]string, len(requiredSets))
	for k, v := range requiredSets {
		out[k] = v
	}
	return out
}

func parse(t *testing.T, out string) []k8sObject {
	t.Helper()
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

func render(t *testing.T, sets map[string]string) []k8sObject {
	t.Helper()
	out, err := helmTemplate(sets)
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	return parse(t, out)
}

func named(t *testing.T, objs []k8sObject, kind, name string) k8sObject {
	t.Helper()
	for _, o := range objs {
		if o.Kind == kind && o.Metadata.Name == name {
			return o
		}
	}
	t.Fatalf("no %s/%s rendered", kind, name)
	return k8sObject{}
}

func envMap(o k8sObject) map[string]string {
	env := map[string]string{}
	for _, e := range o.Spec.Template.Spec.Containers[0].Env {
		env[e.Name] = e.Value
	}
	return env
}

func secretRef(o k8sObject, name string) string {
	for _, e := range o.Spec.Template.Spec.Containers[0].Env {
		if e.Name == name && e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
			return e.ValueFrom.SecretKeyRef.Name + "/" + e.ValueFrom.SecretKeyRef.Key
		}
	}
	return ""
}

func TestFailsWithoutEachRequiredValue(t *testing.T) {
	for key := range requiredSets {
		t.Run(key, func(t *testing.T) {
			// Arrange
			sets := baseSets()
			delete(sets, key)

			// Act
			out, err := helmTemplate(sets)

			// Assert
			if err == nil {
				t.Fatalf("rendered without %s; the process would refuse to start or run an unintended build", key)
			}
			if !strings.Contains(out, "required") {
				t.Errorf("error does not explain the missing value: %s", out)
			}
		})
	}
}

func TestProcessRunsNonRootWithReadOnlyRootFilesystem(t *testing.T) {
	// Arrange
	objs := render(t, baseSets())

	for _, name := range []string{"function-admin"} {
		t.Run(name, func(t *testing.T) {
			// Act
			spec := named(t, objs, "Deployment", name).Spec.Template.Spec
			c := spec.Containers[0]

			// Assert
			if spec.ServiceAccountName != name {
				t.Errorf("serviceAccountName = %q, want %q", spec.ServiceAccountName, name)
			}
			if spec.SecurityContext.RunAsNonRoot == nil || !*spec.SecurityContext.RunAsNonRoot {
				t.Error("pod must set runAsNonRoot")
			}
			if c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
				t.Error("container must disable privilege escalation")
			}
			if c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
				t.Error("container must use a read-only root filesystem")
			}
		})
	}
}

func TestServicesExposeEachListenerAtItsProcessPort(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	admin := named(t, objs, "Service", "function-admin")
	adminEnv := envMap(named(t, objs, "Deployment", "function-admin"))

	// Assert
	got := map[string]int{}
	for _, p := range admin.Spec.Ports {
		got[p.Name] = p.Port
	}
	if got["http"] != 8115 || got["svc-operator"] != 8116 || len(got) != 2 {
		t.Errorf("function-admin ports = %+v, want http=8115 svc-operator=8116", got)
	}
	if adminEnv["FUNCTION_ADMIN_HTTP_ADDR"] != ":8115" || adminEnv["FUNCTION_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"] != ":8116" {
		t.Errorf("function-admin listener addrs = %q / %q must match the Service ports",
			adminEnv["FUNCTION_ADMIN_HTTP_ADDR"], adminEnv["FUNCTION_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"])
	}
}

func TestRequiredConfigAndHydraSecretReachTheProcesses(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	admin := named(t, objs, "Deployment", "function-admin")

	// Assert
	for name, want := range map[string]string{
		"FUNCTION_ADMIN_IAM_PLATFORM_ADMIN_ADDR": "http://iam-admin.paas-system:8090",
		"FUNCTION_ADMIN_PROJECT_ADDR":            "https://platform.example.com",
		"FUNCTION_ADMIN_HYDRA_TOKEN_URL":         "https://platform.example.com/oauth2/token",
		"FUNCTION_ADMIN_HYDRA_CLIENT_ID":         "function-admin",
		"IAM_NODEAGENT_SOCKET_PATH":              "/var/run/minerva/authz.sock",
	} {
		if got := envMap(admin)[name]; got != want {
			t.Errorf("function-admin %s = %q, want %q", name, got, want)
		}
	}
	if got := secretRef(admin, "FUNCTION_ADMIN_HYDRA_CLIENT_SECRET"); got != "function-admin-hydra/client-secret" {
		t.Errorf("client secret must come from a secretKeyRef, got %q", got)
	}
}

func TestOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	// Arrange
	objs := render(t, baseSets())
	offAdmin := envMap(named(t, objs, "Deployment", "function-admin"))
	sets := baseSets()
	sets["admin.audit.writerAddr"] = "audit-writer.paas-system:9090"
	sets["admin.config.projectPlatformAdminAddr"] = "http://project-admin.paas-system:8097"
	sets["admin.config.registryHost"] = "registry.example.com"
	sets["admin.config.invokeAddr"] = "traefik.traefik.svc:443"

	// Act
	on := render(t, sets)
	onAdmin := envMap(named(t, on, "Deployment", "function-admin"))

	// Assert
	for _, name := range []string{"FUNCTION_ADMIN_AUDIT_WRITER_ADDR", "FUNCTION_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR", "FUNCTION_ADMIN_REGISTRY_HOST", "FUNCTION_ADMIN_INVOKE_ADDR", "PLATFORM_KUBE_CLUSTERS_DIR"} {
		if _, ok := offAdmin[name]; ok {
			t.Errorf("%s must be absent by default", name)
		}
	}
	if onAdmin["FUNCTION_ADMIN_AUDIT_WRITER_ADDR"] != "audit-writer.paas-system:9090" ||
		onAdmin["FUNCTION_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR"] != "http://project-admin.paas-system:8097" ||
		onAdmin["FUNCTION_ADMIN_REGISTRY_HOST"] != "registry.example.com" ||
		onAdmin["FUNCTION_ADMIN_INVOKE_ADDR"] != "traefik.traefik.svc:443" {
		t.Errorf("optional settings did not reach the process: %v", onAdmin)
	}
}

func TestKubeClustersMountTheSecretAsADirectory(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["kubeClusters.secretName"] = "workload-kubeconfigs"

	// Act
	got := envMap(named(t, render(t, sets), "Deployment", "function-admin"))["PLATFORM_KUBE_CLUSTERS_DIR"]

	// Assert
	if want := "/etc/minerva/kubeconfigs"; got != want {
		t.Errorf("PLATFORM_KUBE_CLUSTERS_DIR = %q, want %q", got, want)
	}
	sets["kubeClusters.tokenClusterIDs[0]"] = "c1"
	delete(sets, "kubeClusters.secretName")
	if out, err := helmTemplate(sets); err == nil {
		t.Fatalf("rendered clusters without a kubeconfig Secret\n%s", out)
	}
}

func TestMountsTheNodeAgentSocketDirectoryReadOnly(t *testing.T) {
	// Arrange
	objs := render(t, baseSets())

	for _, name := range []string{"function-admin"} {
		// Act
		var ro bool
		for _, m := range named(t, objs, "Deployment", name).Spec.Template.Spec.Containers[0].VolumeMounts {
			if m.MountPath == "/var/run/minerva" {
				ro = m.ReadOnly
			}
		}

		// Assert
		if !ro {
			t.Errorf("%s: the socket directory must be mounted read-only; only the Node Agent creates it", name)
		}
	}
}

func dispatcherSets() map[string]string {
	sets := baseSets()
	for k, v := range map[string]string{
		"dispatcher.enabled":                    "true",
		"dispatcher.image.repository":           "registry.example/minerva/function-trigger-dispatcher",
		"dispatcher.image.tag":                  "v0.0.1",
		"dispatcher.config.pubsubAddr":          "https://platform.example.com",
		"dispatcher.hydra.tokenURL":             "https://platform.example.com/oauth2/token",
		"dispatcher.hydra.clientID":             "function-trigger-dispatcher",
		"dispatcher.hydra.clientSecretRef.name": "function-trigger-dispatcher-hydra",
		"dispatcher.hydra.clientSecretRef.key":  "client-secret",
	} {
		sets[k] = v
	}
	return sets
}

func TestDispatcherIsOffByDefault(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())

	// Assert
	for _, o := range objs {
		if strings.Contains(o.Metadata.Name, "dispatcher") {
			t.Errorf("%s/%s rendered although dispatcher.enabled is false", o.Kind, o.Metadata.Name)
		}
	}
}

func TestDispatcherFailsWithoutEachRequiredValue(t *testing.T) {
	for key := range dispatcherSets() {
		if _, base := requiredSets[key]; base || key == "dispatcher.enabled" {
			continue
		}
		t.Run(key, func(t *testing.T) {
			// Arrange
			sets := dispatcherSets()
			delete(sets, key)

			// Act
			out, err := helmTemplate(sets)

			// Assert
			if err == nil {
				t.Fatalf("rendered without %s; the process would refuse to start", key)
			}
			if !strings.Contains(out, "required") {
				t.Errorf("error does not explain the missing value: %s", out)
			}
		})
	}
}

func TestDispatcherRunsHardenedWithItsOwnTokenAndSingleReplica(t *testing.T) {
	// Arrange / Act
	d := named(t, render(t, dispatcherSets()), "Deployment", "function-trigger-dispatcher")
	spec := d.Spec.Template.Spec
	c := spec.Containers[0]

	// Assert
	if spec.ServiceAccountName != "function-trigger-dispatcher" {
		t.Errorf("serviceAccountName = %q", spec.ServiceAccountName)
	}
	if spec.AutomountServiceAccountToken != nil && !*spec.AutomountServiceAccountToken {
		t.Error("the dispatcher lists Functions in-cluster and needs its token")
	}
	if spec.SecurityContext.RunAsNonRoot == nil || !*spec.SecurityContext.RunAsNonRoot {
		t.Error("pod must set runAsNonRoot")
	}
	if c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation ||
		c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
		t.Error("container must disable privilege escalation and use a read-only root filesystem")
	}
	if d.Spec.Replicas != 1 {
		t.Errorf("replicas = %d, want 1: two dispatchers would compete for the same Consumers", d.Spec.Replicas)
	}
}

func TestDispatcherReceivesRequiredConfigAndHydraSecret(t *testing.T) {
	// Arrange
	d := named(t, render(t, dispatcherSets()), "Deployment", "function-trigger-dispatcher")

	// Act
	env := envMap(d)

	// Assert
	for name, want := range map[string]string{
		"FUNCTION_TRIGGER_DISPATCHER_PUBSUB_ADDR":     "https://platform.example.com",
		"FUNCTION_TRIGGER_DISPATCHER_HYDRA_TOKEN_URL": "https://platform.example.com/oauth2/token",
		"FUNCTION_TRIGGER_DISPATCHER_HYDRA_CLIENT_ID": "function-trigger-dispatcher",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	if got := secretRef(d, "FUNCTION_TRIGGER_DISPATCHER_HYDRA_CLIENT_SECRET"); got != "function-trigger-dispatcher-hydra/client-secret" {
		t.Errorf("client secret must come from a secretKeyRef, got %q", got)
	}
	if _, ok := env["FUNCTION_TRIGGER_DISPATCHER_SYNC_INTERVAL"]; ok {
		t.Error("optional intervals must be absent unless set so the process defaults apply")
	}
}

func TestDispatcherOptionalDurationsReachTheProcess(t *testing.T) {
	// Arrange
	sets := dispatcherSets()
	sets["dispatcher.config.syncInterval"] = "30s"
	sets["dispatcher.config.callTimeout"] = "2m"

	// Act
	env := envMap(named(t, render(t, sets), "Deployment", "function-trigger-dispatcher"))

	// Assert
	if env["FUNCTION_TRIGGER_DISPATCHER_SYNC_INTERVAL"] != "30s" || env["FUNCTION_TRIGGER_DISPATCHER_CALL_TIMEOUT"] != "2m" {
		t.Errorf("durations did not reach the process: %v", env)
	}
}

func TestDispatcherServesMetricsOnAPortTheScrapeAnnotationNames(t *testing.T) {
	// Arrange / Act
	d := named(t, render(t, dispatcherSets()), "Deployment", "function-trigger-dispatcher")
	env := envMap(d)
	c := d.Spec.Template.Spec.Containers[0]
	ann := d.Spec.Template.Metadata.Annotations

	// Assert: the process listens where the annotation says, or the scrape is a permanent up == 0.
	if env["FUNCTION_TRIGGER_DISPATCHER_METRICS_ADDR"] != ":8127" {
		t.Errorf("FUNCTION_TRIGGER_DISPATCHER_METRICS_ADDR = %q, want :8127", env["FUNCTION_TRIGGER_DISPATCHER_METRICS_ADDR"])
	}
	if ann["paas.dev/scrape"] != "true" || ann["paas.dev/scrape-port"] != "8127" {
		t.Errorf("pod annotations = %v, want paas.dev/scrape=true and paas.dev/scrape-port=8127", ann)
	}
	var found bool
	for _, p := range c.Ports {
		if p.Name == "metrics" && p.ContainerPort == 8127 {
			found = true
		}
	}
	if !found {
		t.Errorf("container ports = %+v, want a metrics port 8127", c.Ports)
	}
}

func TestNetworkPolicyRequiresTheTraefikNamespace(t *testing.T) {
	// Arrange: every required value except the Traefik namespace.
	sets := map[string]string{}
	for k, v := range requiredSets {
		if k != "networkPolicy.traefikNamespace" {
			sets[k] = v
		}
	}

	// Act
	out, err := helmTemplate(sets)

	// Assert: the service trusts X-Minerva-Principal-* headers, so a release
	// without the policy that restricts who can send them must not render.
	if err == nil {
		t.Fatal("helm template succeeded without networkPolicy.traefikNamespace")
	}
	if !strings.Contains(out, "networkPolicy.traefikNamespace is required") {
		t.Errorf("error does not name networkPolicy.traefikNamespace:\n%s", out)
	}
}

func TestNetworkPolicyAdmitsTraefikOnBothListenersAndPrometheus(t *testing.T) {
	// Arrange
	sets := map[string]string{"networkPolicy.prometheusNamespace": "monitoring"}
	for k, v := range requiredSets {
		sets[k] = v
	}

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, want := range []string{"kubernetes.io/metadata.name: \"traefik\"", "port: http", "port: svc-operator", "kubernetes.io/metadata.name: \"monitoring\""} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered output lacks %q", want)
		}
	}
}

// The internal listeners re-verify the caller's token (ADR-0141, IMP-69), so
// the process needs the verifier settings; the audience is the gateway's.
func TestStatusListenerVerifierSettingsReachTheProcess(t *testing.T) {
	out, err := helmTemplate(baseSets())
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	flat := strings.Join(strings.Fields(out), " ")
	for name, v := range map[string]string{
		"FUNCTION_ADMIN_JWKS_URL":     "https://platform.example.com/.well-known/jwks.json",
		"FUNCTION_ADMIN_JWT_ISSUER":   "https://platform.example.com/",
		"FUNCTION_ADMIN_JWT_AUDIENCE": "minerva-gateway",
	} {
		if want := "name: " + name + ` value: "` + v + `"`; !strings.Contains(flat, want) {
			t.Errorf("rendered chart lacks %s", want)
		}
	}
}

// A workload cluster installs this chart for the dispatcher alone (ADR-0110): function-admin is the
// Platform's, so none of its objects, and none of its required values, may be needed there.
func TestAdminCanBeLeftOutSoAWorkloadClusterInstallsTheDispatcherOnly(t *testing.T) {
	// Arrange: no admin.* value at all, and no networkPolicy (it guards function-admin only).
	sets := dispatcherSets()
	for key := range requiredSets {
		delete(sets, key)
	}
	sets["admin.enabled"] = "false"

	// Act
	objs := render(t, sets)

	// Assert
	var got []string
	for _, o := range objs {
		got = append(got, o.Kind+"/"+o.Metadata.Name)
	}
	want := []string{"Deployment/function-trigger-dispatcher", "ServiceAccount/function-trigger-dispatcher"}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("rendered %v, want %v", got, want)
	}
}

// Where another release owns the ServiceAccount (workload-rbac with serviceAccounts.create), the
// chart must not create it a second time: Helm refuses to adopt it.
func TestDispatcherServiceAccountCanBeLeftToAnotherRelease(t *testing.T) {
	// Arrange
	sets := dispatcherSets()
	sets["dispatcher.serviceAccount.create"] = "false"

	// Act
	objs := render(t, sets)

	// Assert
	for _, o := range objs {
		if o.Kind == "ServiceAccount" && o.Metadata.Name == "function-trigger-dispatcher" {
			t.Fatal("rendered the ServiceAccount although dispatcher.serviceAccount.create is false")
		}
	}
	if got := named(t, objs, "Deployment", "function-trigger-dispatcher").Spec.Template.Spec.ServiceAccountName; got != "function-trigger-dispatcher" {
		t.Errorf("serviceAccountName = %q, the Pod must still run as it", got)
	}
}

// From a workload cluster the Platform is TLS with the installation's private CA.
func TestDispatcherPlatformCAAndNATSTLSFirstAreOffUnlessSet(t *testing.T) {
	// Arrange
	off := dispatcherSets()
	on := dispatcherSets()
	on["platformCA.configMapName"] = "platform-ca"
	on["dispatcher.config.natsTLSFirst"] = "true"

	// Act
	offOut, offErr := helmTemplate(off)
	onOut, onErr := helmTemplate(on)

	// Assert
	if offErr != nil || onErr != nil {
		t.Fatalf("helm template: %v %v\n%s%s", offErr, onErr, offOut, onOut)
	}
	for _, name := range []string{"FUNCTION_TRIGGER_DISPATCHER_PLATFORM_CA_FILE", "FUNCTION_TRIGGER_DISPATCHER_NATS_TLS_FIRST", "platform-ca"} {
		if strings.Contains(offOut, name) {
			t.Errorf("%s rendered by default", name)
		}
	}
	d := named(t, parse(t, onOut), "Deployment", "function-trigger-dispatcher")
	env := envMap(d)
	if env["FUNCTION_TRIGGER_DISPATCHER_PLATFORM_CA_FILE"] != "/etc/minerva/platform-ca/ca.crt" || env["FUNCTION_TRIGGER_DISPATCHER_NATS_TLS_FIRST"] != "true" {
		t.Errorf("env = %v", env)
	}
	var mounted bool
	for _, m := range d.Spec.Template.Spec.Containers[0].VolumeMounts {
		mounted = mounted || (m.MountPath == "/etc/minerva/platform-ca" && m.ReadOnly)
	}
	if !mounted || !strings.Contains(onOut, `name: "platform-ca"`) {
		t.Errorf("the CA ConfigMap is not mounted read-only:\n%s", onOut)
	}
}

func TestEachWorkloadClusterGetsATokenOfItsOwnAudience(t *testing.T) {
	tokenassert.PerCluster(t, baseSets(), helmTemplate)
}

func TestInvokeCAIsMountedOnlyWhenNamed(t *testing.T) {
	off := envMap(named(t, render(t, baseSets()), "Deployment", "function-admin"))
	if _, ok := off["FUNCTION_ADMIN_INVOKE_CA_FILE"]; ok {
		t.Error("FUNCTION_ADMIN_INVOKE_CA_FILE must be absent by default")
	}
	sets := baseSets()
	sets["admin.config.invokeAddr"] = "traefik.traefik.svc:443"
	sets["admin.config.invokeCASecret.name"] = "function-invoke-ca"

	on := envMap(named(t, render(t, sets), "Deployment", "function-admin"))

	if got := on["FUNCTION_ADMIN_INVOKE_CA_FILE"]; got != "/etc/minerva/invoke-ca/ca.crt" {
		t.Errorf("FUNCTION_ADMIN_INVOKE_CA_FILE = %q", got)
	}
}
