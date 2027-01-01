// Package projectadminchart holds the Helm chart that deploys project-admin
// (Project Service) into the Platform cluster and a test that guards its
// required wiring: the tenant and internal listeners, the database URL and
// Hydra secrets, the IAM and Organization platform addresses, the node agent
// socket, and the pre-install/pre-upgrade migration Job (the serving process
// never migrates, ADR-0143).
package projectadminchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace":       "traefik",
	"image.repository":                     "registry.example/minerva/project-admin",
	"image.tag":                            "v0.0.1",
	"jwt.jwksURL":                          "https://platform.example.com/.well-known/jwks.json",
	"jwt.issuer":                           "https://platform.example.com/",
	"jwt.audience":                         "minerva-gateway",
	"database.urlSecretRef.name":           "project-database",
	"database.urlSecretRef.key":            "url",
	"config.iamPlatformAdminAddr":          "traefik-internal.traefik.svc.cluster.local:8001",
	"config.organizationPlatformAdminAddr": "organization-admin.organization.svc.cluster.local:8094",
	"hydra.tokenURL":                       "https://platform.example.com/oauth2/token",
	"hydra.clientID":                       "project-admin",
	"hydra.clientSecretRef.name":           "project-admin-hydra",
	"hydra.clientSecretRef.key":            "client-secret",
}

type container struct {
	Image string   `yaml:"image"`
	Args  []string `yaml:"args"`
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
	ServiceAccountName            string `yaml:"serviceAccountName"`
	TerminationGracePeriodSeconds int    `yaml:"terminationGracePeriodSeconds"`
	SecurityContext               struct {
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
		Name        string            `yaml:"name"`
		Namespace   string            `yaml:"namespace"`
		Annotations map[string]string `yaml:"annotations"`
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
	args := []string{"template", "project-admin", ".", "--namespace", "paas-system"}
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
				t.Fatalf("rendered without %s; project-admin would refuse to start", key)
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
	if c.Image != "registry.example/minerva/project-admin:v0.0.1" {
		t.Errorf("image = %q", c.Image)
	}
}

func TestServiceExposesBothListenersAtTheirProcessPorts(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	svc := find(t, objs, "Service")
	env := envMap(find(t, objs, "Deployment").Spec.Template.Spec.Containers[0])

	// Assert
	got := map[string]int{}
	for _, p := range svc.Spec.Ports {
		got[p.Name] = p.Port
	}
	// Port names are capped at 15 characters by the API server.
	if got["http"] != 80 || got["svc-operator"] != 8084 || len(got) != 2 {
		t.Errorf("ports = %+v, want http=80 svc-operator=8084", got)
	}
	if env["PROJECT_ADMIN_HTTP_ADDR"] != ":8082" || env["PROJECT_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"] != ":8084" {
		t.Errorf("listener addrs = %q / %q must match the Service ports",
			env["PROJECT_ADMIN_HTTP_ADDR"], env["PROJECT_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"])
	}
}

func TestRequiredConfigAndSecretsReachTheProcess(t *testing.T) {
	// Arrange / Act
	c := find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec.Containers[0]
	env := envMap(c)

	// Assert
	for name, want := range map[string]string{
		"PROJECT_ADMIN_IAM_PLATFORM_ADMIN_ADDR":          "traefik-internal.traefik.svc.cluster.local:8001",
		"PROJECT_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR": "organization-admin.organization.svc.cluster.local:8094",
		"PROJECT_ADMIN_HYDRA_TOKEN_URL":                  "https://platform.example.com/oauth2/token",
		"PROJECT_ADMIN_HYDRA_CLIENT_ID":                  "project-admin",
		"IAM_NODEAGENT_SOCKET_PATH":                      "/var/run/minerva/authz.sock",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	if got := secretRef(c, "PROJECT_ADMIN_DATABASE_URL"); got != "project-database/url" {
		t.Errorf("database URL must come from a secretKeyRef, got %q", got)
	}
	if got := secretRef(c, "PROJECT_ADMIN_HYDRA_CLIENT_SECRET"); got != "project-admin-hydra/client-secret" {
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

func TestPodGracePeriodOutlastsTheShutdownSequence(t *testing.T) {
	// Arrange / Act
	spec := find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec

	// Assert: 10s preStop + 20s drain + 10s audit flush + 5s telemetry (.env.example's
	// shutdown note) must fit before SIGKILL.
	if spec.TerminationGracePeriodSeconds <= 45 {
		t.Errorf("terminationGracePeriodSeconds = %d, must exceed the 45s shutdown sequence", spec.TerminationGracePeriodSeconds)
	}
}

func TestPodsCarryTheAuditSenderLabel(t *testing.T) {
	// Arrange / Act
	labels := find(t, render(t, baseSets()), "Deployment").Spec.Template.Metadata.Labels

	// Assert: audit-network-policies admits ingest senders by this label.
	if labels["app.kubernetes.io/name"] != "project-admin" {
		t.Errorf("pod labels = %v, want app.kubernetes.io/name=project-admin", labels)
	}
}

func TestMigrationJobRunsBeforeTheReplicasWithOnlyTheDatabaseURL(t *testing.T) {
	// Arrange / Act
	job := find(t, render(t, baseSets()), "Job")
	spec := job.Spec.Template.Spec
	c := spec.Containers[0]

	// Assert
	if got := job.Metadata.Annotations["helm.sh/hook"]; got != "pre-install,pre-upgrade" {
		t.Errorf("helm.sh/hook = %q, want pre-install,pre-upgrade", got)
	}
	if len(c.Args) != 1 || c.Args[0] != "migrate" {
		t.Errorf("args = %v, want [migrate]", c.Args)
	}
	if c.Image != deploymentContainer(t, baseSets()).Image {
		t.Errorf("image = %q, want the serving image", c.Image)
	}
	if got := secretRef(c, "PROJECT_ADMIN_DATABASE_URL"); got != "project-database/url" {
		t.Errorf("database URL = %q, want a secretKeyRef to project-database/url", got)
	}
	if len(c.Env) != 1 {
		t.Errorf("env = %+v; the Job must receive nothing but the database URL", c.Env)
	}
	if spec.SecurityContext.RunAsNonRoot == nil || !*spec.SecurityContext.RunAsNonRoot {
		t.Error("pod must set runAsNonRoot")
	}
	if c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
		t.Error("container must use a read-only root filesystem")
	}
}

func TestMigrationJobUsesItsOwnDatabaseURLWhenGivenSoTheDDLCredentialStaysOffTheServingPods(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["migrationJob.databaseUrlSecretRef.name"] = "project-migrate-database"
	sets["migrationJob.databaseUrlSecretRef.key"] = "url"

	// Act
	job := find(t, render(t, sets), "Job").Spec.Template.Spec.Containers[0]
	serving := deploymentContainer(t, sets)

	// Assert
	if got := secretRef(job, "PROJECT_ADMIN_DATABASE_URL"); got != "project-migrate-database/url" {
		t.Errorf("Job database URL = %q, want the migrate Secret", got)
	}
	if got := secretRef(serving, "PROJECT_ADMIN_DATABASE_URL"); got != "project-database/url" {
		t.Errorf("serving database URL = %q, must stay on the runtime Secret", got)
	}
}

func TestOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	optional := []string{
		"PROJECT_ADMIN_AUTHZ_FALLBACK_ADDR", "PROJECT_ADMIN_DATABASE_MAX_CONNS",
		"PROJECT_ADMIN_SHUTDOWN_TIMEOUT", "PROJECT_ADMIN_AUDIT_WRITER_ADDR",
		"PROJECT_ADMIN_AUDIT_SOURCE_SERVICE", "PROJECT_ADMIN_NOTIFICATION_WORKER_ADDR",
		"PROJECT_ADMIN_NOTIFICATION_SOURCE_SERVICE", "PROJECT_ADMIN_NATS_URL",
		"PROJECT_ADMIN_NATS_REPLICAS", "PROJECT_ADMIN_CLUSTERS_FILE", "OTEL_EXPORTER_OTLP_ENDPOINT",
	}
	t.Run("unset", func(t *testing.T) {
		env := envMap(find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec.Containers[0])
		for _, name := range optional {
			if _, ok := env[name]; ok {
				t.Errorf("%s is set by default; the process default must apply", name)
			}
		}
	})
	t.Run("set", func(t *testing.T) {
		sets := baseSets()
		sets["authz.fallbackAddr"] = "iam-authz.paas-system:9095"
		sets["config.databaseMaxConns"] = "8"
		sets["config.shutdownTimeout"] = "20s"
		sets["audit.writerAddr"] = "audit-writer.paas-system:9096"
		sets["audit.sourceService"] = "project"
		sets["notification.workerAddr"] = "notification-worker.paas-system:9097"
		sets["notification.sourceService"] = "project"
		sets["nats.url"] = "nats://nats.paas-system:4222"
		sets["nats.replicas"] = "3"
		sets["otlpEndpoint"] = "http://otel-collector:4318"
		env := envMap(find(t, render(t, sets), "Deployment").Spec.Template.Spec.Containers[0])
		for name, want := range map[string]string{
			"PROJECT_ADMIN_AUTHZ_FALLBACK_ADDR":         "iam-authz.paas-system:9095",
			"PROJECT_ADMIN_DATABASE_MAX_CONNS":          "8",
			"PROJECT_ADMIN_SHUTDOWN_TIMEOUT":            "20s",
			"PROJECT_ADMIN_AUDIT_WRITER_ADDR":           "audit-writer.paas-system:9096",
			"PROJECT_ADMIN_AUDIT_SOURCE_SERVICE":        "project",
			"PROJECT_ADMIN_NOTIFICATION_WORKER_ADDR":    "notification-worker.paas-system:9097",
			"PROJECT_ADMIN_NOTIFICATION_SOURCE_SERVICE": "project",
			"PROJECT_ADMIN_NATS_URL":                    "nats://nats.paas-system:4222",
			"PROJECT_ADMIN_NATS_REPLICAS":               "3",
			"OTEL_EXPORTER_OTLP_ENDPOINT":               "http://otel-collector:4318",
		} {
			if env[name] != want {
				t.Errorf("%s = %q, want %q", name, env[name], want)
			}
		}
	})
}

func TestNetworkPolicyAdmitsTraefikOnBothListenersAndPrometheusOnTheScrapePortOnly(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["networkPolicy.traefikNamespace"] = "traefik"
	sets["networkPolicy.prometheusNamespace"] = "monitoring"

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	if np.Spec.PodSelector.MatchLabels["app"] != "project-admin" {
		t.Errorf("podSelector = %v, want app=project-admin", np.Spec.PodSelector.MatchLabels)
	}
	if len(np.Spec.PolicyTypes) != 1 || np.Spec.PolicyTypes[0] != "Ingress" {
		t.Errorf("policyTypes = %v, want only Ingress", np.Spec.PolicyTypes)
	}
	got := map[string]string{}
	for _, rule := range np.Spec.Ingress {
		if len(rule.From) != 1 {
			t.Fatalf("ingress rule = %+v, want one source each", rule)
		}
		var ports []string
		for _, p := range rule.Ports {
			ports = append(ports, p.Port)
		}
		got[rule.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]] = strings.Join(ports, ",")
	}
	want := map[string]string{"traefik": "http,svc-operator", "monitoring": "http"}
	for ns, ports := range want {
		if got[ns] != ports {
			t.Errorf("namespace %s admitted on %q, want %q", ns, got[ns], ports)
		}
	}
	if len(got) != len(want) {
		t.Errorf("admitted namespaces = %v, want exactly %v", got, want)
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

// The internal listeners re-verify the caller's token (ADR-0141, IMP-69), so
// the process needs the verifier settings; the audience is the gateway's.
func TestStatusListenerVerifierSettingsReachTheProcess(t *testing.T) {
	out, err := helmTemplate(baseSets())
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	flat := strings.Join(strings.Fields(out), " ")
	for name, v := range map[string]string{
		"PROJECT_ADMIN_JWKS_URL":     "https://platform.example.com/.well-known/jwks.json",
		"PROJECT_ADMIN_JWT_ISSUER":   "https://platform.example.com/",
		"PROJECT_ADMIN_JWT_AUDIENCE": "minerva-gateway",
	} {
		if want := "name: " + name + ` value: "` + v + `"`; !strings.Contains(flat, want) {
			t.Errorf("rendered chart lacks %s", want)
		}
	}
}

func deploymentContainer(t *testing.T, sets map[string]string) container {
	t.Helper()
	return find(t, render(t, sets), "Deployment").Spec.Template.Spec.Containers[0]
}

func TestDefaultClusterUnusedIsPassedOnlyWhenSet(t *testing.T) {
	for value, want := range map[string]string{"": "", "false": "", "true": "true"} {
		sets := baseSets()
		if value != "" {
			sets["defaultClusterUnused"] = value
		}

		env := envMap(find(t, render(t, sets), "Deployment").Spec.Template.Spec.Containers[0])

		if got := env["PROJECT_ADMIN_DEFAULT_CLUSTER_UNUSED"]; got != want {
			t.Errorf("defaultClusterUnused=%q: env = %q, want %q", value, got, want)
		}
	}
}

// The capacity notice settings (ADR-0146) are always passed, so the values show
// what is in force. 0 is a setting, not "unset": it must reach the process.
func TestCapacitySettingsReachTheProcessZeroIncluded(t *testing.T) {
	defaults := map[string]string{
		"PROJECT_ADMIN_CAPACITY_STANDBY_TARGET":           "1",
		"PROJECT_ADMIN_CAPACITY_STANDBY_LEAD_DAYS":        "7",
		"PROJECT_ADMIN_CAPACITY_HARDWARE_LEAD_DAYS":       "60",
		"PROJECT_ADMIN_CAPACITY_MARGIN_DAYS":              "7",
		"PROJECT_ADMIN_CAPACITY_MIN_REMAINING_UNITS":      "8000",
		"PROJECT_ADMIN_CAPACITY_MIN_REMAINING_FUNCTIONS":  "480",
		"PROJECT_ADMIN_CAPACITY_AUTO_ACTIVATE":            "false",
		"PROJECT_ADMIN_CAPACITY_ACTIVATE_BELOW_UNITS":     "8000",
		"PROJECT_ADMIN_CAPACITY_ACTIVATE_BELOW_FUNCTIONS": "480",
	}
	env := envMap(deploymentContainer(t, baseSets()))
	for name, want := range defaults {
		if env[name] != want {
			t.Errorf("default %s = %q, want %q", name, env[name], want)
		}
	}

	sets := baseSets()
	sets["capacity.standbyTarget"] = "0"
	sets["capacity.minRemainingUnits"] = "100000"
	sets["capacity.autoActivate.enabled"] = "true"
	sets["capacity.autoActivate.belowUnits"] = "0"
	env = envMap(deploymentContainer(t, sets))
	for name, want := range map[string]string{
		"PROJECT_ADMIN_CAPACITY_STANDBY_TARGET":       "0",
		"PROJECT_ADMIN_CAPACITY_MIN_REMAINING_UNITS":  "100000",
		"PROJECT_ADMIN_CAPACITY_AUTO_ACTIVATE":        "true",
		"PROJECT_ADMIN_CAPACITY_ACTIVATE_BELOW_UNITS": "0",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
}

func TestClusterListIsAMountedFileThatIsReadAgainNotAnEnvironmentValue(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["clusters[0].id"] = "w1"
	sets["clusters[0].arch"] = "amd64"

	// Act
	out, err := helmTemplate(sets)
	env := envMap(find(t, render(t, sets), "Deployment").Spec.Template.Spec.Containers[0])

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	if got, want := env["PROJECT_ADMIN_CLUSTERS_FILE"], "/etc/minerva/clusters/clusters.json"; got != want {
		t.Errorf("PROJECT_ADMIN_CLUSTERS_FILE = %q, want %q", got, want)
	}
	if _, ok := env["PROJECT_ADMIN_CLUSTERS"]; ok {
		t.Error("the list is still passed as an environment value, which only a restart reads")
	}
	for _, want := range []string{"kind: ConfigMap", "name: project-admin-clusters", `\"id\":\"w1\"`, "mountPath: /etc/minerva/clusters"} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart lacks %q", want)
		}
	}
	if strings.Contains(out, "subPath") {
		t.Error("the list is mounted with subPath, which the kubelet never updates")
	}
}

func TestNoClusterListMountsNothing(t *testing.T) {
	out, err := helmTemplate(baseSets())

	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	if strings.Contains(out, "project-admin-clusters") {
		t.Error("a ConfigMap or mount was rendered without any cluster")
	}
}
