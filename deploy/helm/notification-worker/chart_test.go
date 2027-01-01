// Package notificationworkerchart holds the Helm chart that deploys
// notification-worker (Notification Service's ingest process,
// docs/design/notification-service-design.md) into the Platform cluster and a test that
// guards its required wiring: the ingest gRPC listener, the ServiceOperator
// listener, the JWT verification settings, the fan-out credentials and the
// NetworkPolicy's ingest callers.
package notificationworkerchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// requiredSets are the values notification-worker refuses to start without.
// Fan-out is mandatory here (not the process's opt-in): without it
// notification_recipients is never written and recipients silently get nothing.
var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace": "traefik",
	"image.repository":               "registry.example/minerva/notification-worker",
	"image.tag":                      "v0.0.1",
	"database.urlSecretRef.name":     "notification-database",
	"database.urlSecretRef.key":      "url",
	"config.jwksURL":                 "https://platform.example.com/.well-known/jwks.json",
	"config.jwtIssuer":               "https://platform.example.com/",
	"config.iamPlatformAdminAddr":    "iam-admin.iam:8083",
	"config.iamAdminAddr":            "iam-admin.iam:80",
	"hydra.tokenURL":                 "https://platform.example.com/oauth2/token",
	"hydra.clientID":                 "notification-worker",
	"hydra.clientSecretRef.name":     "notification-worker-hydra",
	"hydra.clientSecretRef.key":      "client-secret",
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
		Name      string `yaml:"name"`
		MountPath string `yaml:"mountPath"`
		ReadOnly  bool   `yaml:"readOnly"`
	} `yaml:"volumeMounts"`
	SecurityContext struct {
		AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
		ReadOnlyRootFilesystem   *bool `yaml:"readOnlyRootFilesystem"`
	} `yaml:"securityContext"`
}

type podSpec struct {
	ServiceAccountName string `yaml:"serviceAccountName"`
	SecurityContext    struct {
		RunAsNonRoot *bool `yaml:"runAsNonRoot"`
	} `yaml:"securityContext"`
	Volumes []struct {
		Name     string `yaml:"name"`
		HostPath *struct {
			Path string `yaml:"path"`
		} `yaml:"hostPath"`
	} `yaml:"volumes"`
	Containers []container `yaml:"containers"`
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Spec struct {
		Replicas    int `yaml:"replicas"`
		PodSelector struct {
			MatchLabels map[string]string `yaml:"matchLabels"`
		} `yaml:"podSelector"`
		PolicyTypes []string `yaml:"policyTypes"`
		Ingress     []struct {
			From []struct {
				NamespaceSelector struct {
					MatchLabels map[string]string `yaml:"matchLabels"`
				} `yaml:"namespaceSelector"`
			} `yaml:"from"`
			Ports []struct {
				Port string `yaml:"port"`
			} `yaml:"ports"`
		} `yaml:"ingress"`
		Ports []struct {
			Name string `yaml:"name"`
			Port int    `yaml:"port"`
		} `yaml:"ports"`
		Template struct {
			Metadata struct {
				Labels map[string]string `yaml:"labels"`
			} `yaml:"metadata"`
			Spec podSpec `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "notification-worker", ".", "--namespace", "notification"}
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

func has(objs []k8sObject, kind string) bool {
	for _, o := range objs {
		if o.Kind == kind {
			return true
		}
	}
	return false
}

func envMap(c container) map[string]string {
	env := map[string]string{}
	for _, e := range c.Env {
		env[e.Name] = e.Value
	}
	return env
}

func secretRef(c container, name string) string {
	for _, e := range c.Env {
		if e.Name == name && e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
			return e.ValueFrom.SecretKeyRef.Name + "/" + e.ValueFrom.SecretKeyRef.Key
		}
	}
	return ""
}

func deploymentContainer(t *testing.T, sets map[string]string) container {
	t.Helper()
	return find(t, render(t, sets), "Deployment").Spec.Template.Spec.Containers[0]
}

// admittedPorts maps each admitted namespace to the ports it may reach, merging
// every ingress rule and every `from` entry in a rule.
func admittedPorts(np k8sObject) map[string]string {
	got := map[string][]string{}
	for _, rule := range np.Spec.Ingress {
		var ports []string
		for _, p := range rule.Ports {
			ports = append(ports, p.Port)
		}
		for _, from := range rule.From {
			ns := from.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]
			got[ns] = append(got[ns], ports...)
		}
	}
	out := map[string]string{}
	for ns, ports := range got {
		out[ns] = strings.Join(ports, ",")
	}
	return out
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
				t.Fatalf("rendered without %s; notification-worker would refuse to start or silently skip fan-out", key)
			}
			if !strings.Contains(out, "required") {
				t.Errorf("error does not explain the missing value: %s", out)
			}
		})
	}
}

func TestRunsNonRootWithReadOnlyRootFilesystem(t *testing.T) {
	// Arrange / Act
	spec := find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec
	c := spec.Containers[0]

	// Assert
	if spec.SecurityContext.RunAsNonRoot == nil || !*spec.SecurityContext.RunAsNonRoot {
		t.Error("pod must set runAsNonRoot")
	}
	if c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
		t.Error("container must disable privilege escalation")
	}
	if c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
		t.Error("container must use a read-only root filesystem")
	}
	if c.Image != "registry.example/minerva/notification-worker:v0.0.1" {
		t.Errorf("image = %q", c.Image)
	}
}

func TestServiceExposesIngestAndServiceOperatorListenersAtTheirProcessPorts(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	svc := find(t, objs, "Service")
	c := find(t, objs, "Deployment").Spec.Template.Spec.Containers[0]
	env := envMap(c)

	// Assert
	got := map[string]int{}
	for _, p := range svc.Spec.Ports {
		got[p.Name] = p.Port
		// Port names are capped at 15 characters by the API server.
		if len(p.Name) > 15 {
			t.Errorf("port name %q exceeds 15 characters", p.Name)
		}
	}
	// deploy/helm/traefik/dynamic/workload-platform-routers.yml dials :9097 and
	// service-operator-routers.yml dials :8092; both must match the Service.
	if got["grpc"] != 9097 || got["svc-operator"] != 8092 || len(got) != 2 {
		t.Errorf("service ports = %v, want grpc=9097 svc-operator=8092", got)
	}
	if env["NOTIFICATION_WORKER_GRPC_ADDR"] != ":9097" || env["NOTIFICATION_WORKER_SERVICE_OPERATOR_HTTP_ADDR"] != ":8092" {
		t.Errorf("listener addrs = %q / %q", env["NOTIFICATION_WORKER_GRPC_ADDR"], env["NOTIFICATION_WORKER_SERVICE_OPERATOR_HTTP_ADDR"])
	}
	if env["NOTIFICATION_WORKER_METRICS_ADDR"] != ":8090" {
		t.Errorf("NOTIFICATION_WORKER_METRICS_ADDR = %q, want :8090", env["NOTIFICATION_WORKER_METRICS_ADDR"])
	}
	metricsPorts := 0
	for _, p := range c.Ports {
		if p.Name == "metrics" && p.ContainerPort == 8090 {
			metricsPorts++
		}
	}
	if metricsPorts != 1 {
		t.Errorf("container must declare the metrics port 8090 once, got %d", metricsPorts)
	}
}

func TestRunsTwoReplicasSoIngestSurvivesOneLoss(t *testing.T) {
	if got := find(t, render(t, baseSets()), "Deployment").Spec.Replicas; got != 2 {
		t.Errorf("replicas = %d, want 2", got)
	}
}

func TestRequiredConfigAndSecretsReachTheProcess(t *testing.T) {
	// Arrange / Act
	c := deploymentContainer(t, baseSets())
	env := envMap(c)

	// Assert
	for name, want := range map[string]string{
		"NOTIFICATION_WORKER_JWKS_URL":                "https://platform.example.com/.well-known/jwks.json",
		"NOTIFICATION_WORKER_JWT_ISSUER":              "https://platform.example.com/",
		"NOTIFICATION_WORKER_IAM_PLATFORM_ADMIN_ADDR": "iam-admin.iam:8083",
		"NOTIFICATION_WORKER_IAM_ADMIN_ADDR":          "iam-admin.iam:80",
		"NOTIFICATION_WORKER_HYDRA_TOKEN_URL":         "https://platform.example.com/oauth2/token",
		"NOTIFICATION_WORKER_HYDRA_CLIENT_ID":         "notification-worker",
		"IAM_NODEAGENT_SOCKET_PATH":                   "/var/run/minerva/authz.sock",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	if got := secretRef(c, "NOTIFICATION_WORKER_DATABASE_URL"); got != "notification-database/url" {
		t.Errorf("database URL must come from a secretKeyRef, got %q", got)
	}
	if got := secretRef(c, "NOTIFICATION_WORKER_HYDRA_CLIENT_SECRET"); got != "notification-worker-hydra/client-secret" {
		t.Errorf("client secret must come from a secretKeyRef, got %q", got)
	}
}

func TestMountsTheNodeAgentSocketDirectoryReadOnly(t *testing.T) {
	// Arrange / Act
	spec := find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec

	// Assert
	var hostPath string
	for _, v := range spec.Volumes {
		if v.Name == "authz-socket-dir" && v.HostPath != nil {
			hostPath = v.HostPath.Path
		}
	}
	if hostPath != "/var/run/minerva" {
		t.Errorf("authz socket hostPath = %q, want /var/run/minerva", hostPath)
	}
	for _, m := range spec.Containers[0].VolumeMounts {
		if m.Name == "authz-socket-dir" && m.MountPath == "/var/run/minerva" && m.ReadOnly {
			return
		}
	}
	t.Error("the socket directory must be mounted read-only at /var/run/minerva")
}

func TestOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	optional := []string{
		"NOTIFICATION_WORKER_JWT_AUDIENCE", "NOTIFICATION_WORKER_GRPC_MAX_CONNECTION_AGE",
		"NOTIFICATION_WORKER_SHUTDOWN_TIMEOUT", "NOTIFICATION_WORKER_DATABASE_MAX_CONNS",
		"NOTIFICATION_WORKER_AUTHZ_FALLBACK_ADDR", "OTEL_EXPORTER_OTLP_ENDPOINT",
	}
	t.Run("unset", func(t *testing.T) {
		env := envMap(deploymentContainer(t, baseSets()))
		for _, name := range optional {
			if _, ok := env[name]; ok {
				t.Errorf("%s is set by default; the process default must apply", name)
			}
		}
	})
	t.Run("set", func(t *testing.T) {
		sets := baseSets()
		sets["config.jwtAudience"] = "minerva-notification-ingest"
		sets["config.grpcMaxConnectionAge"] = "5m"
		sets["config.shutdownTimeout"] = "25s"
		sets["config.databaseMaxConns"] = "8"
		sets["authz.fallbackAddr"] = "iam-authz.paas-system:9095"
		sets["otlpEndpoint"] = "http://otel-collector:4318"
		env := envMap(deploymentContainer(t, sets))
		for name, want := range map[string]string{
			"NOTIFICATION_WORKER_JWT_AUDIENCE":            "minerva-notification-ingest",
			"NOTIFICATION_WORKER_GRPC_MAX_CONNECTION_AGE": "5m",
			"NOTIFICATION_WORKER_SHUTDOWN_TIMEOUT":        "25s",
			"NOTIFICATION_WORKER_DATABASE_MAX_CONNS":      "8",
			"NOTIFICATION_WORKER_AUTHZ_FALLBACK_ADDR":     "iam-authz.paas-system:9095",
			"OTEL_EXPORTER_OTLP_ENDPOINT":                 "http://otel-collector:4318",
		} {
			if env[name] != want {
				t.Errorf("%s = %q, want %q", name, env[name], want)
			}
		}
	})
}

func TestRendersNoMigrationJobBecauseTheWorkerDoesNotMigrate(t *testing.T) {
	// notification-admin owns the schema and migrates it at startup; the worker
	// only connects (cmd/notification-worker/config.go). Install order is
	// therefore a runbook concern, not a Job hook.
	if has(render(t, baseSets()), "Job") {
		t.Error("a migration Job must not render: the schema belongs to notification-admin")
	}
}

func TestNetworkPolicyAdmitsTraefikAndCallersOnIngestAndTraefikOnServiceOperator(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["networkPolicy.traefikNamespace"] = "traefik"
	sets["networkPolicy.prometheusNamespace"] = "monitoring"
	sets["networkPolicy.callerNamespaces"] = "{pubsub,routing,project}"

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	if np.Spec.PodSelector.MatchLabels["app"] != "notification-worker" {
		t.Errorf("podSelector = %v, want app=notification-worker", np.Spec.PodSelector.MatchLabels)
	}
	if len(np.Spec.PolicyTypes) != 1 || np.Spec.PolicyTypes[0] != "Ingress" {
		t.Errorf("policyTypes = %v, want only Ingress (egress reaches IAM, Hydra and the database)", np.Spec.PolicyTypes)
	}
	got := admittedPorts(np)
	want := map[string]string{
		"traefik":    "grpc,svc-operator",
		"pubsub":     "grpc",
		"routing":    "grpc",
		"project":    "grpc",
		"monitoring": "metrics",
	}
	for ns, ports := range want {
		if got[ns] != ports {
			t.Errorf("namespace %s admitted on %q, want %q", ns, got[ns], ports)
		}
	}
	if len(got) != len(want) {
		t.Errorf("admitted namespaces = %v, want exactly %v", got, want)
	}
}

func TestPodsCarryTheStandardNameLabel(t *testing.T) {
	labels := find(t, render(t, requiredSets), "Deployment").Spec.Template.Metadata.Labels
	if labels["app.kubernetes.io/name"] != "notification-worker" {
		t.Errorf("pod labels = %v, want app.kubernetes.io/name=notification-worker", labels)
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

// ServiceOperatorService's listener re-verifies the caller's token (ADR-0141,
// IMP-69) against the gateway audience, not the ingest-only one the worker's
// own senders are checked against.
func TestServiceOperatorListenerVerifiesAgainstTheGatewayAudience(t *testing.T) {
	out, err := helmTemplate(baseSets())
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	flat := strings.Join(strings.Fields(out), " ")
	if want := `name: NOTIFICATION_WORKER_SERVICE_OPERATOR_JWT_AUDIENCE value: "minerva-gateway"`; !strings.Contains(flat, want) {
		t.Errorf("rendered chart lacks %s", want)
	}
	if strings.Contains(flat, `name: NOTIFICATION_WORKER_JWT_AUDIENCE value: "minerva-gateway"`) {
		t.Error("the ingest audience must not become the gateway audience")
	}
}

func TestDestinationDeliveryIsOffUnlessItsKeyIsConfigured(t *testing.T) {
	// Arrange
	c := deploymentContainer(t, baseSets())

	// Act
	env := envMap(c)

	// Assert
	if _, ok := env["NOTIFICATION_WORKER_SECRET_ENCRYPTION_KEY_REF"]; ok {
		t.Error("NOTIFICATION_WORKER_SECRET_ENCRYPTION_KEY_REF is set by default")
	}
}

func TestDestinationKeyRefAndItsSecretAreWiredWhenConfigured(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["secretEncryptionKeyRef"] = "k1=env:NOTIFICATION_MASTER_KEY"
	sets["secretEnv[0].name"] = "NOTIFICATION_MASTER_KEY"
	sets["secretEnv[0].secretRef.name"] = "notification-master-key"
	sets["secretEnv[0].secretRef.key"] = "key"

	// Act
	c := deploymentContainer(t, sets)

	// Assert
	if got := envMap(c)["NOTIFICATION_WORKER_SECRET_ENCRYPTION_KEY_REF"]; got != "k1=env:NOTIFICATION_MASTER_KEY" {
		t.Errorf("key ref = %q", got)
	}
	if got := secretRef(c, "NOTIFICATION_MASTER_KEY"); got != "notification-master-key/key" {
		t.Errorf("master key secret ref = %q", got)
	}
}
