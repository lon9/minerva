// Package pubsubadminchart holds the Helm chart that deploys pubsub-admin into
// the Platform cluster (ADR-0097, ADR-0106) and a test that guards its
// required wiring and the Secret access it needs to keep NATS signing seeds.
package pubsubadminchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace":   "traefik",
	"image.repository":                 "registry.example/minerva/pubsub-admin",
	"image.tag":                        "v0.0.1",
	"jwt.jwksURL":                      "https://platform.example.com/.well-known/jwks.json",
	"jwt.issuer":                       "https://platform.example.com/",
	"jwt.audience":                     "minerva-gateway",
	"config.databaseURLSecretRef.name": "pubsub-db",
	"config.databaseURLSecretRef.key":  "url",
	"config.natsURL":                   "nats://nats-tenant.pubsub:4222",
	"config.publicNATSURL":             "tls://nats.example.com:4222",
	"config.systemCredsSecretRef.name": "nats-tenant-sys",
	"config.systemCredsSecretRef.key":  "sys.creds",
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Rules []struct {
		Resources []string `yaml:"resources"`
		Verbs     []string `yaml:"verbs"`
	} `yaml:"rules"`
	Spec struct {
		Ports []struct {
			Name string `yaml:"name"`
			Port int    `yaml:"port"`
		} `yaml:"ports"`
		Template struct {
			Spec struct {
				ServiceAccountName string `yaml:"serviceAccountName"`
				SecurityContext    struct {
					RunAsNonRoot *bool `yaml:"runAsNonRoot"`
				} `yaml:"securityContext"`
				Containers []struct {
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
				} `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "pubsub-admin", ".", "--namespace", "paas-system"}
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

func envMap(o k8sObject) map[string]string {
	env := map[string]string{}
	for _, e := range o.Spec.Template.Spec.Containers[0].Env {
		env[e.Name] = e.Value
	}
	return env
}

func secretRef(dep k8sObject, name string) string {
	for _, e := range dep.Spec.Template.Spec.Containers[0].Env {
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
				t.Fatalf("rendered without %s; pubsub-admin would refuse to start", key)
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
	if spec.ServiceAccountName != "pubsub-admin" {
		t.Errorf("serviceAccountName = %q, want pubsub-admin", spec.ServiceAccountName)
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
}

func TestServiceExposesBothListenersAtTheirProcessPorts(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	svc := find(t, objs, "Service")
	env := envMap(find(t, objs, "Deployment"))

	// Assert
	got := map[string]int{}
	for _, p := range svc.Spec.Ports {
		got[p.Name] = p.Port
	}
	// Port names are capped at 15 characters by the API server (found on the
	// real kind cluster: "service-operator" is 16), hence "svc-operator".
	if got["http"] != 8113 || got["svc-operator"] != 8114 || len(got) != 2 {
		t.Errorf("ports = %+v, want http=8113 svc-operator=8114", got)
	}
	if env["PUBSUB_ADMIN_HTTP_ADDR"] != ":8113" || env["PUBSUB_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"] != ":8114" {
		t.Errorf("listener addrs = %q / %q must match the Service ports",
			env["PUBSUB_ADMIN_HTTP_ADDR"], env["PUBSUB_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"])
	}
}

func TestRequiredConfigAndSecretsReachTheProcess(t *testing.T) {
	// Arrange / Act
	dep := find(t, render(t, baseSets()), "Deployment")
	env := envMap(dep)

	// Assert
	for name, want := range map[string]string{
		"PUBSUB_ADMIN_NATS_URL":          "nats://nats-tenant.pubsub:4222",
		"PUBSUB_ADMIN_PUBLIC_NATS_URL":   "tls://nats.example.com:4222",
		"PUBSUB_ADMIN_NATS_SYSTEM_CREDS": "/etc/minerva/nats/sys.creds",
		"PUBSUB_ADMIN_KEY_NAMESPACE":     "paas-system",
		"IAM_NODEAGENT_SOCKET_PATH":      "/var/run/minerva/authz.sock",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	if got := secretRef(dep, "PUBSUB_ADMIN_DATABASE_URL"); got != "pubsub-db/url" {
		t.Errorf("database URL carries a password and must come from a secretKeyRef, got %q", got)
	}
	var credsMounted bool
	for _, m := range dep.Spec.Template.Spec.Containers[0].VolumeMounts {
		if m.MountPath == "/etc/minerva/nats" {
			credsMounted = m.ReadOnly
		}
	}
	if !credsMounted {
		t.Error("the system creds Secret must be mounted read-only at /etc/minerva/nats")
	}
}

func TestOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	// Arrange
	off := envMap(find(t, render(t, baseSets()), "Deployment"))
	sets := baseSets()
	sets["audit.writerAddr"] = "audit-writer.paas-system:9090"
	sets["notification.workerAddr"] = "notification-worker.paas-system:9097"
	sets["config.maxTopics"] = "50"
	sets["hydra.tokenURL"] = "https://platform.example.com/oauth2/token"
	sets["hydra.clientID"] = "pubsub-admin"
	sets["hydra.clientSecretRef.name"] = "pubsub-admin-hydra"
	sets["hydra.clientSecretRef.key"] = "client-secret"

	// Act
	on := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	for _, name := range []string{"PUBSUB_ADMIN_AUDIT_WRITER_ADDR", "PUBSUB_ADMIN_NOTIFICATION_WORKER_ADDR", "PUBSUB_ADMIN_MAX_TOPICS"} {
		if _, ok := off[name]; ok {
			t.Errorf("%s must be absent by default", name)
		}
	}
	if on["PUBSUB_ADMIN_AUDIT_WRITER_ADDR"] != "audit-writer.paas-system:9090" ||
		on["PUBSUB_ADMIN_NOTIFICATION_WORKER_ADDR"] != "notification-worker.paas-system:9097" ||
		on["PUBSUB_ADMIN_MAX_TOPICS"] != "50" {
		t.Errorf("optional settings did not reach the process: %v", on)
	}
}

func TestHydraCredentialsAreRequiredOnlyWhenAuditOrNotificationIsOn(t *testing.T) {
	// Arrange
	if _, err := helmTemplate(baseSets()); err != nil {
		t.Fatalf("rendering without audit/notification must not need hydra: %v", err)
	}
	sets := baseSets()
	sets["audit.writerAddr"] = "audit-writer.paas-system:9090"

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err == nil {
		t.Fatalf("rendered audit without hydra credentials; the process could not authenticate\n%s", out)
	}
	if !strings.Contains(out, "hydra.") {
		t.Errorf("error does not name the missing hydra value: %s", out)
	}
	sets["hydra.tokenURL"] = "https://platform.example.com/oauth2/token"
	sets["hydra.clientID"] = "pubsub-admin"
	sets["hydra.clientSecretRef.name"] = "pubsub-admin-hydra"
	sets["hydra.clientSecretRef.key"] = "client-secret"
	dep := find(t, render(t, sets), "Deployment")
	if got := secretRef(dep, "PUBSUB_ADMIN_HYDRA_CLIENT_SECRET"); got != "pubsub-admin-hydra/client-secret" {
		t.Errorf("client secret must come from a secretKeyRef, got %q", got)
	}
}

func TestSigningSeedAccessIsALocalRoleOnSecretsOnly(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	role := find(t, objs, "Role")

	// Assert
	if role.Metadata.Namespace != "paas-system" {
		t.Errorf("Role namespace = %q, want the key namespace paas-system", role.Metadata.Namespace)
	}
	for _, o := range objs {
		if o.Kind == "ClusterRole" {
			t.Error("signing seeds are namespaced Secrets; a ClusterRole would expose every namespace's Secrets")
		}
	}
	if len(role.Rules) != 1 || strings.Join(role.Rules[0].Resources, ",") != "secrets" {
		t.Fatalf("rules = %+v, want a single rule on secrets", role.Rules)
	}
	// SecretKeyStore only gets, creates and deletes; no list/watch/update.
	if got := strings.Join(role.Rules[0].Verbs, ","); got != "get,create,delete" {
		t.Errorf("verbs = %q, want get,create,delete", got)
	}
}

func TestKeyNamespaceOverrideMovesTheRoleAndTheEnv(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["config.keyNamespace"] = "pubsub-keys"

	// Act
	objs := render(t, sets)

	// Assert
	if got := find(t, objs, "Role").Metadata.Namespace; got != "pubsub-keys" {
		t.Errorf("Role namespace = %q, want pubsub-keys", got)
	}
	if got := envMap(find(t, objs, "Deployment"))["PUBSUB_ADMIN_KEY_NAMESPACE"]; got != "pubsub-keys" {
		t.Errorf("PUBSUB_ADMIN_KEY_NAMESPACE = %q, want pubsub-keys", got)
	}
}

// A Stream cannot have more replicas than the Tenant NATS has servers, and the process
// defaults to 3: a single-node cluster (Kind) must be able to lower it.
func TestStreamReplicasReachTheProcessOnlyWhenSet(t *testing.T) {
	// Arrange
	off := envMap(find(t, render(t, baseSets()), "Deployment"))
	sets := baseSets()
	sets["config.natsReplicas"] = "1"

	// Act
	on := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	if _, ok := off["PUBSUB_ADMIN_NATS_REPLICAS"]; ok {
		t.Error("PUBSUB_ADMIN_NATS_REPLICAS must be absent by default (the process default is 3)")
	}
	if on["PUBSUB_ADMIN_NATS_REPLICAS"] != "1" {
		t.Errorf("PUBSUB_ADMIN_NATS_REPLICAS = %q, want 1", on["PUBSUB_ADMIN_NATS_REPLICAS"])
	}
}

func TestAccountStorageCapReachesTheProcessOnlyWhenSet(t *testing.T) {
	off := envMap(find(t, render(t, baseSets()), "Deployment"))
	sets := baseSets()
	sets["config.accountMaxDiskBytes"] = "2147483648"

	on := envMap(find(t, render(t, sets), "Deployment"))

	if _, ok := off["PUBSUB_ADMIN_ACCOUNT_MAX_DISK_BYTES"]; ok {
		t.Error("PUBSUB_ADMIN_ACCOUNT_MAX_DISK_BYTES must be absent by default")
	}
	if on["PUBSUB_ADMIN_ACCOUNT_MAX_DISK_BYTES"] != "2147483648" {
		t.Errorf("PUBSUB_ADMIN_ACCOUNT_MAX_DISK_BYTES = %q, want the plain number", on["PUBSUB_ADMIN_ACCOUNT_MAX_DISK_BYTES"])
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
		"PUBSUB_ADMIN_JWKS_URL":     "https://platform.example.com/.well-known/jwks.json",
		"PUBSUB_ADMIN_JWT_ISSUER":   "https://platform.example.com/",
		"PUBSUB_ADMIN_JWT_AUDIENCE": "minerva-gateway",
	} {
		if want := "name: " + name + ` value: "` + v + `"`; !strings.Contains(flat, want) {
			t.Errorf("rendered chart lacks %s", want)
		}
	}
}
