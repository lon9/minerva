// Package manifestadminchart holds the Helm chart that deploys manifest-admin (ADR-0179) into
// the Platform cluster and a test that guards its required wiring: the two listeners, the
// gateway the caller's token is forwarded to, and the absence of any Kubernetes API access.
package manifestadminchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace": "traefik",
	"image.repository":               "registry.example/minerva/manifest-admin",
	"image.tag":                      "v0.0.1",
	"jwt.jwksURL":                    "https://platform.example.com/.well-known/jwks.json",
	"jwt.issuer":                     "https://platform.example.com/",
	"jwt.audience":                   "minerva-gateway",
	"gatewayURL":                     "traefik.traefik.svc.cluster.local:8000",
	"database.urlSecretRef.name":     "manifest-database",
	"database.urlSecretRef.key":      "url",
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
	ServiceAccountName           string `yaml:"serviceAccountName"`
	AutomountServiceAccountToken *bool  `yaml:"automountServiceAccountToken"`
	RestartPolicy                string `yaml:"restartPolicy"`
	SecurityContext              struct {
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
		BackoffLimit *int `yaml:"backoffLimit"`
		Template     struct {
			Spec podSpec `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "manifest-admin", ".", "--namespace", "paas-system"}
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

func TestFailsWithoutEachRequiredValue(t *testing.T) {
	for key := range requiredSets {
		t.Run(key, func(t *testing.T) {
			sets := baseSets()
			delete(sets, key)

			out, err := helmTemplate(sets)

			if err == nil {
				t.Fatalf("rendered without %s; manifest-admin would refuse to start", key)
			}
			if !strings.Contains(out, "required") {
				t.Errorf("error does not explain the missing value: %s", out)
			}
		})
	}
}

func TestDeploymentForwardsToTheGatewayAndTouchesNoKubernetesAPI(t *testing.T) {
	objs := render(t, baseSets())

	spec := find(t, objs, "Deployment").Spec.Template.Spec
	env := envMap(spec.Containers[0])
	if got := env["MANIFEST_ADMIN_GATEWAY_URL"]; got != "traefik.traefik.svc.cluster.local:8000" {
		t.Errorf("gateway = %q", got)
	}
	if env["MANIFEST_ADMIN_HTTP_ADDR"] != ":8134" || env["MANIFEST_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"] != ":8135" {
		t.Errorf("listeners = %q %q", env["MANIFEST_ADMIN_HTTP_ADDR"], env["MANIFEST_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"])
	}
	if spec.AutomountServiceAccountToken == nil || *spec.AutomountServiceAccountToken {
		t.Error("the Pod must not mount a ServiceAccount token")
	}
	for _, v := range spec.Containers[0].Env {
		if v.ValueFrom != nil && v.Name != "MANIFEST_ADMIN_DATABASE_URL" {
			t.Errorf("%s comes from a Secret; without audit only the database URL does", v.Name)
		}
	}
}

func TestOnlyTraefikReachesTheListeners(t *testing.T) {
	policy := find(t, render(t, baseSets()), "NetworkPolicy")

	for _, rule := range policy.Spec.Ingress {
		for _, from := range rule.From {
			if got := from.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]; got != "traefik" {
				t.Errorf("ingress admitted from %q", got)
			}
		}
	}
}

// The migration Job gets the database URL and nothing else.
func TestMigrationJob(t *testing.T) {
	job := find(t, render(t, baseSets()), "Job")
	containers := job.Spec.Template.Spec.Containers
	if len(containers) != 1 || strings.Join(containers[0].Args, " ") != "migrate" {
		t.Fatalf("migration containers = %+v", containers)
	}
	env := envMap(containers[0])
	if _, ok := env["MANIFEST_ADMIN_DATABASE_URL"]; !ok || len(env) != 1 {
		t.Errorf("migration env = %v, want only MANIFEST_ADMIN_DATABASE_URL", env)
	}
}

func TestAuditNeedsACredential(t *testing.T) {
	sets := baseSets()
	sets["audit.writerAddr"] = "audit-writer:9096"
	if _, err := helmTemplate(sets); err == nil {
		t.Error("audit.writerAddr without a hydra credential must not render")
	}
}

func TestPublishingNeedsBothAddressesAndACredential(t *testing.T) {
	for _, only := range []string{"config.organizationPlatformAdminAddr", "config.projectPlatformAdminAddr"} {
		sets := baseSets()
		sets[only] = "x:1"
		if _, err := helmTemplate(sets); err == nil {
			t.Errorf("%s alone rendered", only)
		}
	}
	sets := baseSets()
	sets["config.organizationPlatformAdminAddr"] = "org:1"
	sets["config.projectPlatformAdminAddr"] = "project:1"
	if _, err := helmTemplate(sets); err == nil {
		t.Error("rendered without the Hydra credential")
	}
	sets["hydra.tokenURL"] = "http://hydra/token"
	sets["hydra.clientID"] = "id"
	sets["hydra.clientSecretRef.name"] = "s"
	sets["hydra.clientSecretRef.key"] = "k"
	env := envMap(find(t, render(t, sets), "Deployment").Spec.Template.Spec.Containers[0])
	if env["MANIFEST_ADMIN_HYDRA_CLIENT_ID"] != "id" || env["MANIFEST_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR"] != "project:1" {
		t.Errorf("env = %v", env)
	}
}
