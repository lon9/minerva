// Package iamadminchart holds the Helm chart that deploys iam-admin (IAM Admin,
// ADR-0005) into the iam namespace and a test that guards its required wiring:
// the Hydra and database secrets, the login and key references, the public and
// internal (IamPlatformAdminService, ServiceOperatorService) listeners and the
// node agent socket the authz client dials first.
package iamadminchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/deploy/helm/internal/caassert"
)

// releaseNamespace is the namespace deploy/helm/traefik/dynamic and deploy/helm/prometheus
// already address iam-admin in (iam-admin.iam.svc.cluster.local).
const releaseNamespace = "iam"

var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace": "traefik",
	"networkPolicy.hydraNamespace":   "hydra",
	"image.repository":               "registry.example/minerva/iam-admin",
	"image.tag":                      "v0.0.1",
	"jwt.jwksURL":                    "https://platform.example.com/.well-known/jwks.json",
	"jwt.issuer":                     "https://platform.example.com/",
	"jwt.audience":                   "minerva-gateway",
	"database.urlSecretRef.name":     "iam-admin-database",
	"database.urlSecretRef.key":      "url",
	"valkey.addr":                    "valkey.iam.svc.cluster.local:6379",
	"hydra.adminURL":                 "http://hydra-admin.hydra.svc.cluster.local:4445",
	"hydra.publicURL":                "https://platform.example.com",
	"hydra.clientID":                 "iam-admin",
	"hydra.clientSecretRef.name":     "iam-admin-hydra",
	"hydra.clientSecretRef.key":      "client-secret",
	"login.redirectURL":              "https://platform.example.com/iam/login/callback",
	"login.secretEncryptionKeyRef":   "k1=env:IAM_ADMIN_MASTER_KEY_K1",
	"authz.fallbackAddr":             "iam-authz.iam.svc.cluster.local:9095",
}

type envVar struct {
	Name      string `yaml:"name"`
	Value     string `yaml:"value"`
	ValueFrom *struct {
		SecretKeyRef *struct {
			Name string `yaml:"name"`
			Key  string `yaml:"key"`
		} `yaml:"secretKeyRef"`
	} `yaml:"valueFrom"`
}

type container struct {
	Image string   `yaml:"image"`
	Args  []string `yaml:"args"`
	Ports []struct {
		Name          string `yaml:"name"`
		ContainerPort int    `yaml:"containerPort"`
	} `yaml:"ports"`
	Env          []envVar `yaml:"env"`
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
				PodSelector struct {
					MatchLabels map[string]string `yaml:"matchLabels"`
				} `yaml:"podSelector"`
			} `yaml:"from"`
			Ports []struct {
				Port string `yaml:"port"`
			} `yaml:"ports"`
		} `yaml:"ingress"`
		Ports []struct {
			Name       string `yaml:"name"`
			Port       int    `yaml:"port"`
			TargetPort string `yaml:"targetPort"`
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
	args := []string{"template", "iam-admin", ".", "--namespace", releaseNamespace}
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

func deploymentContainer(t *testing.T, sets map[string]string) container {
	t.Helper()
	return find(t, render(t, sets), "Deployment").Spec.Template.Spec.Containers[0]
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
				t.Fatalf("rendered without %s; iam-admin would refuse to start", key)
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
	if c.Image != "registry.example/minerva/iam-admin:v0.0.1" {
		t.Errorf("image = %q", c.Image)
	}
	if spec.ServiceAccountName != "iam-admin" {
		t.Errorf("serviceAccountName = %q, want iam-admin", spec.ServiceAccountName)
	}
}

func TestServiceFrontsThePublicListenerOnPort80AndThePlatformListenerOnItsOwnPort(t *testing.T) {
	// Arrange
	objs := render(t, baseSets())
	svc := find(t, objs, "Service")
	c := find(t, objs, "Deployment").Spec.Template.Spec.Containers[0]
	env := envMap(c)

	// Act
	got := map[string]int{}
	target := map[string]string{}
	for _, p := range svc.Spec.Ports {
		got[p.Name] = p.Port
		target[p.Name] = p.TargetPort
	}

	// Assert
	// Traefik dials h2c://iam-admin.iam.svc.cluster.local without a port (port 80)
	// and the internal entryPoint's ServiceOperatorService route on 8083.
	if svc.Metadata.Name != "iam-admin" || svc.Metadata.Namespace != releaseNamespace {
		t.Errorf("service = %s/%s, want iam/iam-admin", svc.Metadata.Namespace, svc.Metadata.Name)
	}
	if got["http"] != 80 || got["platform"] != 8083 || len(got) != 2 {
		t.Errorf("ports = %+v, want http=80 platform=8083", got)
	}
	if target["http"] != "http" || target["platform"] != "platform" {
		t.Errorf("targetPorts = %+v, want the named container ports", target)
	}
	if env["IAM_ADMIN_HTTP_ADDR"] != ":8081" || env["IAM_ADMIN_PLATFORM_HTTP_ADDR"] != ":8083" {
		t.Errorf("listener addrs = %q / %q", env["IAM_ADMIN_HTTP_ADDR"], env["IAM_ADMIN_PLATFORM_HTTP_ADDR"])
	}
	ports := map[string]int{}
	for _, p := range c.Ports {
		ports[p.Name] = p.ContainerPort
	}
	if ports["http"] != 8081 || ports["platform"] != 8083 {
		t.Errorf("container ports = %v, want http=8081 platform=8083", ports)
	}
}

func TestRunsTwoReplicasSoAReplicaCanServeWhileAnotherRolls(t *testing.T) {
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
		"IAM_ADMIN_VALKEY_ADDR":               "valkey.iam.svc.cluster.local:6379",
		"IAM_ADMIN_HYDRA_ADMIN_URL":           "http://hydra-admin.hydra.svc.cluster.local:4445",
		"IAM_ADMIN_HYDRA_PUBLIC_URL":          "https://platform.example.com",
		"IAM_ADMIN_HYDRA_CLIENT_ID":           "iam-admin",
		"IAM_ADMIN_LOGIN_REDIRECT_URL":        "https://platform.example.com/iam/login/callback",
		"IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF": "k1=env:IAM_ADMIN_MASTER_KEY_K1",
		"IAM_NODEAGENT_SOCKET_PATH":           "/var/run/minerva/authz.sock",
		"IAM_ADMIN_AUTHZ_FALLBACK_ADDR":       "iam-authz.iam.svc.cluster.local:9095",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	if got := secretRef(c, "IAM_ADMIN_DATABASE_URL"); got != "iam-admin-database/url" {
		t.Errorf("database URL must come from a secretKeyRef, got %q", got)
	}
	if got := secretRef(c, "IAM_ADMIN_HYDRA_CLIENT_SECRET"); got != "iam-admin-hydra/client-secret" {
		t.Errorf("Hydra client secret must come from a secretKeyRef, got %q", got)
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

func TestSecretEnvEntriesBecomeSecretKeyRefsForTheReferencesTheProcessResolves(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["secretEnv[0].name"] = "LOGIN_GOOGLE_CLIENT_SECRET"
	sets["secretEnv[0].secretRef.name"] = "iam-login-google"
	sets["secretEnv[0].secretRef.key"] = "client-secret"
	sets["secretEnv[1].name"] = "IAM_ADMIN_MASTER_KEY_K1"
	sets["secretEnv[1].secretRef.name"] = "iam-master-keys"
	sets["secretEnv[1].secretRef.key"] = "k1"

	// Act
	c := deploymentContainer(t, sets)

	// Assert
	if got := secretRef(c, "LOGIN_GOOGLE_CLIENT_SECRET"); got != "iam-login-google/client-secret" {
		t.Errorf("LOGIN_GOOGLE_CLIENT_SECRET = %q, want a secretKeyRef", got)
	}
	if got := secretRef(c, "IAM_ADMIN_MASTER_KEY_K1"); got != "iam-master-keys/k1" {
		t.Errorf("IAM_ADMIN_MASTER_KEY_K1 = %q, want a secretKeyRef", got)
	}
}

func TestClientRegistrationsAreCommaJoinedAndOnlyRenderedWhenSet(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["clients.webConsole.clientID"] = "web-console"
	sets["clients.webConsole.redirectURLs"] = "{https://console.example.com/auth/callback,https://console2.example.com/auth/callback}"
	sets["clients.webConsole.postLogoutRedirectURLs"] = "{https://console.example.com/login}"

	// Act
	env := envMap(deploymentContainer(t, sets))

	// Assert
	if env["IAM_ADMIN_WEB_CONSOLE_CLIENT_ID"] != "web-console" {
		t.Errorf("IAM_ADMIN_WEB_CONSOLE_CLIENT_ID = %q", env["IAM_ADMIN_WEB_CONSOLE_CLIENT_ID"])
	}
	if got := env["IAM_ADMIN_WEB_CONSOLE_REDIRECT_URLS"]; got != "https://console.example.com/auth/callback,https://console2.example.com/auth/callback" {
		t.Errorf("IAM_ADMIN_WEB_CONSOLE_REDIRECT_URLS = %q, want the comma-joined list", got)
	}
	if got := env["IAM_ADMIN_WEB_CONSOLE_POST_LOGOUT_REDIRECT_URLS"]; got != "https://console.example.com/login" {
		t.Errorf("IAM_ADMIN_WEB_CONSOLE_POST_LOGOUT_REDIRECT_URLS = %q", got)
	}
}

func TestOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	optional := []string{
		"IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL", "IAM_ADMIN_LOGIN_PROVIDERS",
		"IAM_ADMIN_WEB_CONSOLE_CLIENT_ID", "IAM_ADMIN_OPERATOR_CONSOLE_CLIENT_ID",
		"IAM_ADMIN_CLI_CLIENT_ID", "IAM_ADMIN_HYDRA_BROWSER_URL",
		"IAM_ADMIN_AUDIT_WRITER_ADDR", "IAM_ADMIN_AUDIT_SOURCE_SERVICE",
		"IAM_ADMIN_NOTIFICATION_WORKER_ADDR", "IAM_ADMIN_NOTIFICATION_SOURCE_SERVICE",
		"IAM_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR",
		"IAM_ADMIN_NATS_URL", "IAM_ADMIN_NATS_REPLICAS",
		"IAM_ADMIN_WORKLOAD_IDENTITY_PROJECT_PLATFORM_ADDR",
		"IAM_ADMIN_APPLICATION_PLATFORM_ADDR", "IAM_ADMIN_FUNCTION_PLATFORM_ADDR",
		"IAM_ADMIN_DATABASE_MAX_CONNS", "IAM_ADMIN_VALKEY_PIPELINE_MULTIPLEX",
		"IAM_ADMIN_SHUTDOWN_TIMEOUT", "OTEL_EXPORTER_OTLP_ENDPOINT",
	}
	env := envMap(deploymentContainer(t, baseSets()))
	for _, name := range optional {
		if _, ok := env[name]; ok {
			t.Errorf("%s is set by default; the process default must apply", name)
		}
	}
}

// VS Code in a remote window can only come back through vscode.dev (ADR-0165).
func TestMCPClientsMayReturnToVSCodeByDefault(t *testing.T) {
	env := envMap(deploymentContainer(t, baseSets()))

	if got := env["IAM_ADMIN_MCP_REGISTRATION_REDIRECT_HOSTS"]; got != "vscode.dev,insiders.vscode.dev" {
		t.Errorf("IAM_ADMIN_MCP_REGISTRATION_REDIRECT_HOSTS = %q", got)
	}
}

func TestOptionalSettingsReachTheProcessWhenSet(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["bootstrapOperator.email"] = "operator@example.com"
	sets["bootstrapOperator.provider"] = "google"
	sets["clients.operatorConsole.clientID"] = "operator-console"
	sets["clients.cli.clientID"] = "minerva-cli"
	sets["audit.writerAddr"] = "audit-writer.audit.svc.cluster.local:9097"
	sets["audit.sourceService"] = "iam"
	sets["notification.workerAddr"] = "notification-worker.notification.svc.cluster.local:9092"
	sets["notification.sourceService"] = "iam"
	sets["organizationPlatformAdminAddr"] = "organization-admin.organization.svc.cluster.local:8094"
	sets["nats.url"] = "nats://nats.nats.svc.cluster.local:4222"
	sets["nats.replicas"] = "3"
	sets["workloadIdentity.projectPlatformAddr"] = "project-admin.project.svc.cluster.local:8113"
	sets["workloadIdentity.clientID"] = "workload-identity-exchanger"
	sets["workloadIdentity.clientSecretRef.name"] = "iam-workload-identity"
	sets["workloadIdentity.clientSecretRef.key"] = "client-secret"
	sets["workloadIdentity.trustSyncInterval"] = "5m"
	sets["workloadIdentity.audience"] = "http://hydra.example.com/oauth2/token"
	sets["workloadIdentity.pullAudience"] = "minerva-registry-pull"
	sets["applicationPlatformAddr"] = "application-admin.application.svc.cluster.local:8001"
	sets["functionPlatformAddr"] = "function-admin.function.svc.cluster.local:8001"
	sets["config.databaseMaxConns"] = "10"
	sets["config.shutdownTimeout"] = "30s"
	sets["otlpEndpoint"] = "http://otel-collector:4318"

	// Act
	c := deploymentContainer(t, sets)
	env := envMap(c)

	// Assert
	for name, want := range map[string]string{
		"IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL":                "operator@example.com",
		"IAM_ADMIN_BOOTSTRAP_OPERATOR_PROVIDER":             "google",
		"IAM_ADMIN_OPERATOR_CONSOLE_CLIENT_ID":              "operator-console",
		"IAM_ADMIN_CLI_CLIENT_ID":                           "minerva-cli",
		"IAM_ADMIN_AUDIT_WRITER_ADDR":                       "audit-writer.audit.svc.cluster.local:9097",
		"IAM_ADMIN_AUDIT_SOURCE_SERVICE":                    "iam",
		"IAM_ADMIN_NOTIFICATION_WORKER_ADDR":                "notification-worker.notification.svc.cluster.local:9092",
		"IAM_ADMIN_NOTIFICATION_SOURCE_SERVICE":             "iam",
		"IAM_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR":        "organization-admin.organization.svc.cluster.local:8094",
		"IAM_ADMIN_NATS_URL":                                "nats://nats.nats.svc.cluster.local:4222",
		"IAM_ADMIN_NATS_REPLICAS":                           "3",
		"IAM_ADMIN_WORKLOAD_IDENTITY_PROJECT_PLATFORM_ADDR": "project-admin.project.svc.cluster.local:8113",
		"IAM_ADMIN_WORKLOAD_IDENTITY_CLIENT_ID":             "workload-identity-exchanger",
		"IAM_ADMIN_WORKLOAD_IDENTITY_TRUST_SYNC_INTERVAL":   "5m",
		"IAM_ADMIN_WORKLOAD_IDENTITY_AUDIENCE":              "http://hydra.example.com/oauth2/token",
		"IAM_ADMIN_WORKLOAD_IDENTITY_PULL_AUDIENCE":         "minerva-registry-pull",
		"IAM_ADMIN_APPLICATION_PLATFORM_ADDR":               "application-admin.application.svc.cluster.local:8001",
		"IAM_ADMIN_FUNCTION_PLATFORM_ADDR":                  "function-admin.function.svc.cluster.local:8001",
		"IAM_ADMIN_DATABASE_MAX_CONNS":                      "10",
		"IAM_ADMIN_SHUTDOWN_TIMEOUT":                        "30s",
		"OTEL_EXPORTER_OTLP_ENDPOINT":                       "http://otel-collector:4318",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	if got := secretRef(c, "IAM_ADMIN_WORKLOAD_IDENTITY_CLIENT_SECRET"); got != "iam-workload-identity/client-secret" {
		t.Errorf("workload identity client secret must come from a secretKeyRef, got %q", got)
	}
}

func TestWorkloadIdentityGroupsFailWithoutTheirPrerequisites(t *testing.T) {
	cases := map[string]struct {
		extra map[string]string
		want  string
	}{
		"project platform without its client": {
			extra: map[string]string{"workloadIdentity.projectPlatformAddr": "project-admin.project:8113"},
			want:  "workloadIdentity.clientID is required",
		},
		"application platform without workload identity": {
			extra: map[string]string{"applicationPlatformAddr": "application-admin.application:8001"},
			want:  "workloadIdentity.projectPlatformAddr is required",
		},
		"function platform without application platform": {
			extra: map[string]string{"functionPlatformAddr": "function-admin.function:8001"},
			want:  "applicationPlatformAddr is required",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			sets := baseSets()
			for k, v := range tc.extra {
				sets[k] = v
			}
			out, err := helmTemplate(sets)
			if err == nil {
				t.Fatalf("rendered; iam-admin would refuse to start")
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("error = %s, want it to contain %q", out, tc.want)
			}
		})
	}
}

func TestMigrationJobRunsBeforeTheReplicasWithOnlyTheDatabaseURL(t *testing.T) {
	// Arrange / Act
	job := find(t, render(t, baseSets()), "Job")
	spec := job.Spec.Template.Spec
	c := spec.Containers[0]

	// Assert
	if job.Metadata.Namespace != releaseNamespace {
		t.Errorf("namespace = %q, want %q", job.Metadata.Namespace, releaseNamespace)
	}
	if got := job.Metadata.Annotations["helm.sh/hook"]; got != "pre-install,pre-upgrade" {
		t.Errorf("helm.sh/hook = %q, want pre-install,pre-upgrade", got)
	}
	if len(c.Args) != 1 || c.Args[0] != "migrate" {
		t.Errorf("args = %v, want [migrate]", c.Args)
	}
	if c.Image != "registry.example/minerva/iam-admin:v0.0.1" {
		t.Errorf("image = %q, want the serving image", c.Image)
	}
	if got := secretRef(c, "IAM_ADMIN_DATABASE_URL"); got != "iam-admin-database/url" {
		t.Errorf("database URL = %q, want a secretKeyRef", got)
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
	sets["migrationJob.databaseUrlSecretRef.name"] = "iam-admin-migrate-database"
	sets["migrationJob.databaseUrlSecretRef.key"] = "url"

	// Act
	job := find(t, render(t, sets), "Job").Spec.Template.Spec.Containers[0]
	serving := deploymentContainer(t, sets)

	// Assert
	if got := secretRef(job, "IAM_ADMIN_DATABASE_URL"); got != "iam-admin-migrate-database/url" {
		t.Errorf("Job database URL = %q, want the migrate Secret", got)
	}
	if got := secretRef(serving, "IAM_ADMIN_DATABASE_URL"); got != "iam-admin-database/url" {
		t.Errorf("serving database URL = %q, want the runtime Secret", got)
	}
}

func TestNetworkPolicyAdmitsTraefikOnBothListenersPrometheusAndHydraOnTheHTTPPortOnly(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["networkPolicy.traefikNamespace"] = "traefik"
	sets["networkPolicy.prometheusNamespace"] = "monitoring"

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	if np.Spec.PodSelector.MatchLabels["app"] != "iam-admin" {
		t.Errorf("podSelector = %v, want app=iam-admin", np.Spec.PodSelector.MatchLabels)
	}
	if len(np.Spec.PolicyTypes) != 1 || np.Spec.PolicyTypes[0] != "Ingress" {
		t.Errorf("policyTypes = %v, want only Ingress (egress reaches Hydra, IAM Authz and the platform services)", np.Spec.PolicyTypes)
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
	want := map[string]string{"traefik": "http,platform", "monitoring": "http", "hydra": "http"}
	for ns, ports := range want {
		if got[ns] != ports {
			t.Errorf("namespace %s admitted on %q, want %q", ns, got[ns], ports)
		}
	}
	if len(got) != len(want) {
		t.Errorf("admitted namespaces = %v, want exactly %v", got, want)
	}
	// Hydra's token hook (POST /iam/token-hook) comes from hydra-public only; the
	// admin pod has no business calling the public listener.
	for _, rule := range np.Spec.Ingress {
		from := rule.From[0]
		if from.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "hydra" {
			continue
		}
		if from.PodSelector.MatchLabels["app"] != "hydra-public" {
			t.Errorf("hydra rule podSelector = %v, want app=hydra-public", from.PodSelector.MatchLabels)
		}
	}
}

func TestPodsCarryTheStandardNameLabel(t *testing.T) {
	labels := find(t, render(t, requiredSets), "Deployment").Spec.Template.Metadata.Labels
	if labels["app.kubernetes.io/name"] != "iam-admin" {
		t.Errorf("pod labels = %v, want app.kubernetes.io/name=iam-admin", labels)
	}
}

func TestHydraBrowserURLReachesTheProcessWhenSet(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["hydra.browserURL"] = "http://localhost:4444"

	// Act
	env := envMap(deploymentContainer(t, sets))

	// Assert
	if got := env["IAM_ADMIN_HYDRA_BROWSER_URL"]; got != "http://localhost:4444" {
		t.Errorf("IAM_ADMIN_HYDRA_BROWSER_URL = %q, want http://localhost:4444", got)
	}
}

func TestBootstrapOperatorEmailWithoutProviderFailsTheRender(t *testing.T) {
	// Arrange: an email with no provider would match any IdP that vouches for it (CF-05).
	sets := baseSets()
	sets["bootstrapOperator.email"] = "operator@example.com"

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err == nil || !strings.Contains(out, "bootstrapOperator.provider is required") {
		t.Fatalf("rendered an email-only bootstrap operator (err=%v): %s", err, out)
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

func TestNetworkPolicyRequiresTheHydraNamespace(t *testing.T) {
	// Arrange: every required value except the Hydra namespace.
	sets := map[string]string{}
	for k, v := range requiredSets {
		if k != "networkPolicy.hydraNamespace" {
			sets[k] = v
		}
	}

	// Act
	out, err := helmTemplate(sets)

	// Assert: Hydra calls /iam/token-hook on every token request, so a policy
	// that does not admit it breaks every login (found on the Kind stack, TST-01).
	if err == nil {
		t.Fatal("helm template succeeded without networkPolicy.hydraNamespace")
	}
	if !strings.Contains(out, "networkPolicy.hydraNamespace is required") {
		t.Errorf("error does not name networkPolicy.hydraNamespace:\n%s", out)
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
		"IAM_ADMIN_JWKS_URL":     "https://platform.example.com/.well-known/jwks.json",
		"IAM_ADMIN_JWT_ISSUER":   "https://platform.example.com/",
		"IAM_ADMIN_JWT_AUDIENCE": "minerva-gateway",
	} {
		if want := "name: " + name + ` value: "` + v + `"`; !strings.Contains(flat, want) {
			t.Errorf("rendered chart lacks %s", want)
		}
	}
}

func TestTheCABundleIsMountedOnlyWhenItsConfigMapIsNamed(t *testing.T) {
	// Arrange
	named := baseSets()
	named["clusterCA.configMapName"] = "installation-ca"

	// Act
	without, withoutErr := helmTemplate(baseSets())
	with, withErr := helmTemplate(named)

	// Assert
	if withoutErr != nil || withErr != nil {
		t.Fatalf("helm template: %v / %v", withoutErr, withErr)
	}
	caassert.Absent(t, without, "IAM_ADMIN_CLUSTER_CA_FILE")
	caassert.Mounted(t, with, "IAM_ADMIN_CLUSTER_CA_FILE", "installation-ca")
}

func TestPlainHTTPClusterJWKSIsOffUnlessAskedFor(t *testing.T) {
	// Arrange
	allowed := baseSets()
	allowed["clusterJWKS.allowHTTP"] = "true"

	// Act
	without, withoutErr := helmTemplate(baseSets())
	with, withErr := helmTemplate(allowed)

	// Assert
	if withoutErr != nil || withErr != nil {
		t.Fatalf("helm template: %v / %v", withoutErr, withErr)
	}
	if strings.Contains(without, "IAM_ADMIN_CLUSTER_JWKS_ALLOW_HTTP") {
		t.Error("plain-HTTP cluster JWKS must be off by default")
	}
	if !strings.Contains(with, "IAM_ADMIN_CLUSTER_JWKS_ALLOW_HTTP") {
		t.Error("clusterJWKS.allowHTTP=true must reach the process")
	}
}
