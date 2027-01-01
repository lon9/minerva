// Package hydrachart holds the Helm chart that deploys Ory Hydra, the OAuth2
// authorization server every control-plane service depends on (JWKS, token
// issuance, Admin API), and a test that guards its security posture: JWT access
// tokens with short TTLs, the IAM Admin token hook, the split between the
// public and Admin listeners, and the migration Job.
package hydrachart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"database.dsnSecretRef.name":    "hydra-database",
	"database.dsnSecretRef.key":     "dsn",
	"systemSecretRef.name":          "hydra-system",
	"systemSecretRef.key":           "secret",
	"urls.issuer":                   "https://platform.example.com/",
	"urls.login":                    "https://platform.example.com/iam/login",
	"urls.consent":                  "https://platform.example.com/iam/consent",
	"urls.logout":                   "https://platform.example.com/iam/logout",
	"urls.deviceVerification":       "https://platform.example.com/iam/device/verify",
	"urls.deviceSuccess":            "https://platform.example.com/iam/device/done",
	"tokenHookURL":                  "http://iam-admin.iam.svc.cluster.local/iam/token-hook",
	"tlsTermination.allowFromCIDRs": "{10.0.0.0/8}",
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
	SecurityContext struct {
		AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
		ReadOnlyRootFilesystem   *bool `yaml:"readOnlyRootFilesystem"`
	} `yaml:"securityContext"`
}

type podSpec struct {
	SecurityContext struct {
		RunAsNonRoot *bool `yaml:"runAsNonRoot"`
	} `yaml:"securityContext"`
	Containers []container `yaml:"containers"`
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name        string            `yaml:"name"`
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
	Data map[string]string `yaml:"data"`
	Spec struct {
		Replicas int `yaml:"replicas"`
		Ports    []struct {
			Name string `yaml:"name"`
			Port int    `yaml:"port"`
		} `yaml:"ports"`
		Template struct {
			Metadata struct {
				Labels      map[string]string `yaml:"labels"`
				Annotations map[string]string `yaml:"annotations"`
			} `yaml:"metadata"`
			Spec podSpec `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "hydra", ".", "--namespace", "hydra"}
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

func named(t *testing.T, objs []k8sObject, kind, name string) k8sObject {
	t.Helper()
	for _, o := range objs {
		if o.Kind == kind && o.Metadata.Name == name {
			return o
		}
	}
	t.Fatalf("no %s %q rendered", kind, name)
	return k8sObject{}
}

func secretRef(c container, name string) string {
	for _, e := range c.Env {
		if e.Name == name && e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
			return e.ValueFrom.SecretKeyRef.Name + "/" + e.ValueFrom.SecretKeyRef.Key
		}
	}
	return ""
}

func hydraConfig(t *testing.T, sets map[string]string) map[string]any {
	t.Helper()
	cm := named(t, render(t, sets), "ConfigMap", "hydra")
	var cfg map[string]any
	if err := yaml.Unmarshal([]byte(cm.Data["hydra.yml"]), &cfg); err != nil {
		t.Fatalf("unmarshal hydra.yml: %v", err)
	}
	return cfg
}

func dig(t *testing.T, m map[string]any, path ...string) any {
	t.Helper()
	var cur any = m
	for _, p := range path {
		next, ok := cur.(map[string]any)
		if !ok {
			t.Fatalf("%v: %q is not a map", path, p)
		}
		cur = next[p]
	}
	return cur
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
				t.Fatalf("rendered without %s; Hydra would be misconfigured", key)
			}
			if !strings.Contains(out, "required") {
				t.Errorf("error does not explain the missing value: %s", out)
			}
		})
	}
}

// Guards design doc 3: jwt access tokens (the Gateway verifies them against the
// public JWKS without reaching the Admin API) and the short TTLs that bound
// their non-revocability.
func TestConfigKeepsJWTStrategyAndShortTTLs(t *testing.T) {
	// Arrange / Act
	cfg := hydraConfig(t, baseSets())

	// Assert
	if got := dig(t, cfg, "strategies", "access_token"); got != "jwt" {
		t.Errorf("strategies.access_token = %v, want jwt", got)
	}
	if got := dig(t, cfg, "ttl", "access_token"); got != "10m" {
		t.Errorf("ttl.access_token = %v, want 10m", got)
	}
	if got := dig(t, cfg, "ttl", "refresh_token"); got != "24h" {
		t.Errorf("ttl.refresh_token = %v, want 24h", got)
	}
}

func TestConfigWiresTokenHookAndRedirectURLs(t *testing.T) {
	// Arrange / Act
	cfg := hydraConfig(t, baseSets())

	// Assert
	for path, want := range map[string]string{
		"oauth2.token_hook.url": "http://iam-admin.iam.svc.cluster.local/iam/token-hook",
		"urls.self.issuer":      "https://platform.example.com/",
		"urls.login":            "https://platform.example.com/iam/login",
		"urls.consent":          "https://platform.example.com/iam/consent",
		"urls.logout":           "https://platform.example.com/iam/logout",
		// The device grant's pages are IAM Admin's; Hydra's defaults are placeholders.
		"urls.device.verification": "https://platform.example.com/iam/device/verify",
		"urls.device.success":      "https://platform.example.com/iam/device/done",
		// Typed by hand: no lower case, no look-alikes.
		"oauth2.device_authorization.user_code.character_set": "BCDFGHJKLMNPQRSTVWXZ23456789",
		"ttl.device_user_code":                                "10m",
	} {
		if got := dig(t, cfg, strings.Split(path, ".")...); got != want {
			t.Errorf("%s = %v, want %s", path, got, want)
		}
	}
}

// The iam-network-policies chart restricts the Pods labelled component=admin to
// IAM Admin on 4445 only. A Pod that also served the public listener would be
// cut off from Traefik, so the two listeners are separate Deployments.
func TestPublicAndAdminListenersRunInSeparatePods(t *testing.T) {
	// Arrange
	objs := render(t, baseSets())

	for component, want := range map[string]int{"public": 4444, "admin": 4445} {
		// Act
		d := named(t, objs, "Deployment", "hydra-"+component)
		svc := named(t, objs, "Service", "hydra-"+component)

		// Assert
		labels := d.Spec.Template.Metadata.Labels
		if labels["app.kubernetes.io/name"] != "hydra" || labels["app.kubernetes.io/component"] != component {
			t.Errorf("hydra-%s pod labels = %v", component, labels)
		}
		args := d.Spec.Template.Spec.Containers[0].Args
		if len(args) < 2 || args[0] != "serve" || args[1] != component {
			t.Errorf("hydra-%s args = %v, want serve %s", component, args, component)
		}
		if len(svc.Spec.Ports) != 1 || svc.Spec.Ports[0].Port != want {
			t.Errorf("hydra-%s service ports = %+v, want %d", component, svc.Spec.Ports, want)
		}
	}
}

func TestSecretsComeFromExistingSecretsNotConfig(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())

	// Assert
	for _, name := range []string{"hydra-public", "hydra-admin"} {
		c := named(t, objs, "Deployment", name).Spec.Template.Spec.Containers[0]
		if got := secretRef(c, "DSN"); got != "hydra-database/dsn" {
			t.Errorf("%s DSN = %q", name, got)
		}
		if got := secretRef(c, "SECRETS_SYSTEM"); got != "hydra-system/secret" {
			t.Errorf("%s SECRETS_SYSTEM = %q", name, got)
		}
	}
	cm := named(t, objs, "ConfigMap", "hydra")
	for k, v := range cm.Data {
		if strings.Contains(v, "postgres://") || strings.Contains(strings.ToLower(v), "secrets:") {
			t.Errorf("ConfigMap key %s carries a credential", k)
		}
	}
}

func TestRunsNonRootWithReadOnlyRootFilesystem(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())

	// Assert
	for _, ref := range [][2]string{{"Deployment", "hydra-public"}, {"Deployment", "hydra-admin"}, {"Job", "hydra-migrate"}} {
		spec := named(t, objs, ref[0], ref[1]).Spec.Template.Spec
		c := spec.Containers[0]
		if spec.SecurityContext.RunAsNonRoot == nil || !*spec.SecurityContext.RunAsNonRoot {
			t.Errorf("%s must set runAsNonRoot", ref[1])
		}
		if c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
			t.Errorf("%s must disable privilege escalation", ref[1])
		}
		if c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
			t.Errorf("%s must use a read-only root filesystem", ref[1])
		}
	}
}

func TestMigrationRunsAsPreInstallHookWithOnlyTheDSN(t *testing.T) {
	// Arrange / Act
	job := named(t, render(t, baseSets()), "Job", "hydra-migrate")
	c := job.Spec.Template.Spec.Containers[0]

	// Assert
	if got := job.Metadata.Annotations["helm.sh/hook"]; got != "pre-install,pre-upgrade" {
		t.Errorf("hook = %q", got)
	}
	if strings.Join(c.Args, " ") != "migrate sql -e --yes" {
		t.Errorf("args = %v", c.Args)
	}
	if got := secretRef(c, "DSN"); got != "hydra-database/dsn" {
		t.Errorf("DSN = %q", got)
	}
	if got := secretRef(c, "SECRETS_SYSTEM"); got != "" {
		t.Errorf("migration must not receive the system secret, got %q", got)
	}
}

func TestRunsTwoReplicasEach(t *testing.T) {
	objs := render(t, baseSets())
	for _, name := range []string{"hydra-public", "hydra-admin"} {
		if got := named(t, objs, "Deployment", name).Spec.Replicas; got != 2 {
			t.Errorf("%s replicas = %d, want 2", name, got)
		}
	}
}

// Hydra reads its config file at start, so a changed ConfigMap has to change
// the pod template or the Pods keep serving the old posture.
func TestConfigChangeRollsThePods(t *testing.T) {
	// Arrange
	before := baseSets()
	after := baseSets()
	after["ttl.accessToken"] = "5m"

	// Act
	a := named(t, render(t, before), "Deployment", "hydra-public").Spec.Template.Metadata.Annotations["checksum/config"]
	b := named(t, render(t, after), "Deployment", "hydra-public").Spec.Template.Metadata.Annotations["checksum/config"]

	// Assert
	if a == "" || a == b {
		t.Errorf("checksum/config before=%q after=%q, want both set and different", a, b)
	}
}

// urls.self.public is where Hydra sends the browser back to after a login or
// consent is accepted. It defaults to the issuer, which is wrong whenever the
// issuer is not reachable from the browser (the cluster-internal https name in
// a Kind stack), so it is its own value and absent unless set.
func TestConfigSetsSelfPublicOnlyWhenPublicURLIsGiven(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["urls.publicURL"] = "http://localhost:4444/"

	// Act
	withPublic := hydraConfig(t, sets)
	without := hydraConfig(t, baseSets())

	// Assert
	if got := dig(t, withPublic, "urls", "self", "public"); got != "http://localhost:4444/" {
		t.Errorf("urls.self.public = %v, want http://localhost:4444/", got)
	}
	if got := dig(t, withPublic, "urls", "self", "issuer"); got != "https://platform.example.com/" {
		t.Errorf("urls.self.issuer = %v, must stay the token issuer", got)
	}
	if got := dig(t, without, "urls", "self", "public"); got != nil {
		t.Errorf("urls.self.public = %v, want unset when publicURL is empty", got)
	}
}

func TestConfigAdvertisesRegistrationEndpointWithoutEnablingDynamicRegistration(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["clientRegistrationURL"] = "https://platform.example.com/iam/register"

	// Act
	with := hydraConfig(t, sets)
	without := hydraConfig(t, baseSets())

	// Assert
	if got := dig(t, with, "webfinger", "oidc_discovery", "client_registration_url"); got != "https://platform.example.com/iam/register" {
		t.Errorf("client_registration_url = %v, want IAM Admin's registration endpoint", got)
	}
	if got := dig(t, with, "oidc"); got != nil {
		t.Errorf("oidc = %v: Hydra's own dynamic client registration must stay off (ADR-0165)", got)
	}
	if got := dig(t, without, "webfinger"); got != nil {
		t.Errorf("webfinger = %v, want unset when clientRegistrationURL is empty", got)
	}
}

// With the serving Pods on the transaction-mode Pooler, the migrate Job must keep a session DSN:
// `hydra migrate sql` takes a session advisory lock, which a tx Pooler can split across backends.
func TestMigrationJobCanKeepASessionDSNWhileServingPodsUseAnother(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["database.dsnSecretRef.name"] = "hydra-tx-database"
	sets["migrationJob.dsnSecretRef.name"] = "hydra-database"
	sets["migrationJob.dsnSecretRef.key"] = "dsn"

	// Act
	objs := render(t, sets)

	// Assert
	job := named(t, objs, "Job", "hydra-migrate").Spec.Template.Spec.Containers[0]
	if got := secretRef(job, "DSN"); got != "hydra-database/dsn" {
		t.Errorf("migrate Job DSN = %q, want hydra-database/dsn", got)
	}
	for _, name := range []string{"hydra-public", "hydra-admin"} {
		c := named(t, objs, "Deployment", name).Spec.Template.Spec.Containers[0]
		if got := secretRef(c, "DSN"); got != "hydra-tx-database/dsn" {
			t.Errorf("%s DSN = %q, want hydra-tx-database/dsn", name, got)
		}
	}
}
