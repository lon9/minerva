// Package databasebackupcredentialschart holds the Helm chart that deploys
// cmd/database-backup-credentials into a workload cluster (ADR-0118 Decision 7) and a test that
// guards its required wiring, its single-replica posture and the narrow RBAC it needs.
package databasebackupcredentialschart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/deploy/helm/internal/caassert"
)

// requiredSets are the values the chart refuses to render without; each is a deployment-specific
// address or identity that a default would silently point at the wrong place.
var requiredSets = map[string]string{
	"image.repository":           "registry.example/minerva/database-backup-credentials",
	"image.tag":                  "v0.0.1",
	"storagePlatformAdminAddr":   "storage.example.com:443",
	"hydra.tokenURL":             "https://platform.example.com/oauth2/token",
	"hydra.clientID":             "database-admin",
	"hydra.clientSecretRef.name": "database-admin-hydra",
	"hydra.clientSecretRef.key":  "client-secret",
	"backup.objectStore":         "database-backups",
	"backup.credentialsSecret":   "database-backup-s3",
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Rules []struct {
		APIGroups     []string `yaml:"apiGroups"`
		Resources     []string `yaml:"resources"`
		ResourceNames []string `yaml:"resourceNames"`
		Verbs         []string `yaml:"verbs"`
	} `yaml:"rules"`
	Subjects []struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"subjects"`
	Spec struct {
		PolicyName        string   `yaml:"policyName"`
		ValidationActions []string `yaml:"validationActions"`
		FailurePolicy     string   `yaml:"failurePolicy"`
		MatchConditions   []struct {
			Expression string `yaml:"expression"`
		} `yaml:"matchConditions"`
		Validations []struct {
			Expression string `yaml:"expression"`
		} `yaml:"validations"`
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

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "database-backup-credentials", ".", "--namespace", "paas-system"}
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

func TestRendersTheConfigAsEnvironment(t *testing.T) {
	// Arrange / Act
	c := find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec.Containers[0]

	// Assert
	env := map[string]string{}
	for _, e := range c.Env {
		env[e.Name] = e.Value
	}
	want := map[string]string{
		"DATABASE_BACKUP_CREDENTIALS_STORAGE_PLATFORM_ADMIN_ADDR": "storage.example.com:443",
		"DATABASE_BACKUP_CREDENTIALS_HYDRA_TOKEN_URL":             "https://platform.example.com/oauth2/token",
		"DATABASE_BACKUP_CREDENTIALS_HYDRA_CLIENT_ID":             "database-admin",
		"PLATFORM_DATABASE_BACKUP_OBJECT_STORE":                   "database-backups",
		"PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET":             "database-backup-s3",
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("env %s = %q, want %q", k, env[k], v)
		}
	}
}

func TestReadsTheHydraClientSecretFromASecretNeverAValue(t *testing.T) {
	// Arrange / Act
	c := find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec.Containers[0]

	// Assert
	for _, e := range c.Env {
		if e.Name != "DATABASE_BACKUP_CREDENTIALS_HYDRA_CLIENT_SECRET" {
			continue
		}
		if e.Value != "" {
			t.Fatal("the client secret must not be rendered as a value")
		}
		if e.ValueFrom == nil || e.ValueFrom.SecretKeyRef == nil ||
			e.ValueFrom.SecretKeyRef.Name != "database-admin-hydra" || e.ValueFrom.SecretKeyRef.Key != "client-secret" {
			t.Fatalf("client secret ref = %+v", e.ValueFrom)
		}
		return
	}
	t.Fatal("DATABASE_BACKUP_CREDENTIALS_HYDRA_CLIENT_SECRET is not set")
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
				t.Fatalf("rendered without %s", key)
			}
			if !strings.Contains(out, "required") {
				t.Errorf("error does not explain the missing value: %s", out)
			}
		})
	}
}

func TestRunsAsSingleNonRootReplicaWithServiceAccount(t *testing.T) {
	// Arrange / Act
	dep := find(t, render(t, baseSets()), "Deployment")
	spec := dep.Spec.Template.Spec

	// Assert
	if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 1 {
		t.Errorf("replicas = %v, want fixed 1 (no leader election)", dep.Spec.Replicas)
	}
	if spec.ServiceAccountName != "database-backup-credentials" {
		t.Errorf("serviceAccountName = %q", spec.ServiceAccountName)
	}
	if spec.SecurityContext.RunAsNonRoot == nil || !*spec.SecurityContext.RunAsNonRoot {
		t.Error("pod must set runAsNonRoot")
	}
	c := spec.Containers[0]
	if c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
		t.Error("container must disable privilege escalation")
	}
	if c.Image != "registry.example/minerva/database-backup-credentials:v0.0.1" {
		t.Errorf("image = %q", c.Image)
	}
}

func TestBindsTheServiceAccountInTheReleaseNamespace(t *testing.T) {
	// Arrange / Act
	crb := find(t, render(t, baseSets()), "ClusterRoleBinding")

	// Assert
	if len(crb.Subjects) != 1 || crb.Subjects[0].Name != "database-backup-credentials" || crb.Subjects[0].Namespace != "paas-system" {
		t.Errorf("subjects = %+v", crb.Subjects)
	}
}

func TestClusterRoleIsLimitedToObjectStoresAndTheirCredentialSecrets(t *testing.T) {
	// Arrange / Act
	rules := find(t, render(t, baseSets()), "ClusterRole").Rules

	// Assert
	got := map[string][]string{}
	for _, r := range rules {
		for _, g := range r.APIGroups {
			for _, res := range r.Resources {
				got[g+"/"+res] = append(got[g+"/"+res], r.Verbs...)
			}
		}
	}
	want := map[string][]string{
		"barmancloud.cnpg.io/objectstores": {"get", "list", "watch"},
		// get and update are confined to the one Secret by resourceNames (see the test below);
		// create cannot be, so it is its own rule.
		"/secrets": {"get", "update", "create"},
	}
	if len(got) != len(want) {
		t.Fatalf("rules = %v, want only %v", got, want)
	}
	for res, verbs := range want {
		if strings.Join(got[res], ",") != strings.Join(verbs, ",") {
			t.Errorf("%s verbs = %v, want %v", res, got[res], verbs)
		}
	}
}

// get and update on Secrets carry the configured credential Secret's name, so the sidecar cannot read
// or rewrite any other Secret in an Environment Namespace. create cannot be confined by resourceNames.
func TestSecretReadAndUpdateAreConfinedToTheCredentialSecretName(t *testing.T) {
	// Arrange / Act
	rules := find(t, render(t, baseSets()), "ClusterRole").Rules

	// Assert
	for _, r := range rules {
		if len(r.Resources) != 1 || r.Resources[0] != "secrets" {
			continue
		}
		confined := len(r.ResourceNames) == 1 && r.ResourceNames[0] == requiredSets["backup.credentialsSecret"]
		for _, v := range r.Verbs {
			switch v {
			case "get", "update":
				if !confined {
					t.Errorf("%s on secrets is not limited to resourceNames [%s]: %v", v, requiredSets["backup.credentialsSecret"], r.ResourceNames)
				}
			case "create":
				if len(r.ResourceNames) != 0 {
					t.Errorf("create on secrets carries resourceNames %v, which the API server cannot enforce", r.ResourceNames)
				}
			default:
				t.Errorf("unexpected verb %q on secrets", v)
			}
		}
	}
}

// create cannot be narrowed by RBAC resourceNames, so an admission policy pins the sidecar's
// Secret creates to the configured credential Secret name, inside an env-* Namespace (INV-08).
func TestSecretCreateIsPinnedToTheCredentialSecretByAdmission(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	policy := find(t, objs, "ValidatingAdmissionPolicy")
	binding := find(t, objs, "ValidatingAdmissionPolicyBinding")

	// Assert
	if policy.Spec.FailurePolicy != "Fail" {
		t.Errorf("failurePolicy = %q, want Fail", policy.Spec.FailurePolicy)
	}
	if binding.Spec.PolicyName != policy.Metadata.Name || strings.Join(binding.Spec.ValidationActions, ",") != "Deny" {
		t.Errorf("binding = %+v, want it to Deny policy %s", binding.Spec, policy.Metadata.Name)
	}
	if len(policy.Spec.MatchConditions) != 1 ||
		!strings.Contains(policy.Spec.MatchConditions[0].Expression, "system:serviceaccount:paas-system:database-backup-credentials") {
		t.Errorf("matchConditions = %+v, want only this chart's ServiceAccount to be checked", policy.Spec.MatchConditions)
	}
	if len(policy.Spec.Validations) != 1 {
		t.Fatalf("validations = %+v, want exactly one", policy.Spec.Validations)
	}
	expr := policy.Spec.Validations[0].Expression
	for _, want := range []string{"database-backup-s3", "env-", "object.metadata.name"} {
		if !strings.Contains(expr, want) {
			t.Errorf("validation %q does not mention %q", expr, want)
		}
	}
}

func TestTheCABundleIsMountedOnlyWhenItsConfigMapIsNamed(t *testing.T) {
	// Arrange
	named := baseSets()
	named["platformCA.configMapName"] = "installation-ca"

	// Act
	without, withoutErr := helmTemplate(baseSets())
	with, withErr := helmTemplate(named)

	// Assert
	if withoutErr != nil || withErr != nil {
		t.Fatalf("helm template: %v / %v", withoutErr, withErr)
	}
	caassert.Absent(t, without, "DATABASE_BACKUP_CREDENTIALS_PLATFORM_CA_FILE")
	caassert.Mounted(t, with, "DATABASE_BACKUP_CREDENTIALS_PLATFORM_CA_FILE", "installation-ca")
}
