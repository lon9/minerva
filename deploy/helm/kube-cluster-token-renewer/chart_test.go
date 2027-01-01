package kubeclustertokenrenewer

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const goodValues = `
image: {repository: registry.example/kubectl, tag: "1.31"}
clusters:
  - id: wl2
    kubeconfigSecretRef: {name: wl2-token-issuer, key: kubeconfig}
  - id: wl3
    kubeconfigSecretRef: {name: wl3-token-issuer, key: kubeconfig}
targets:
  - namespace: application
    secretName: kube-clusters
    workloadNamespace: application
    serviceAccount: application-admin
  - namespace: build
    secretName: kube-clusters
    workloadNamespace: build
    serviceAccount: build-admin
`

type obj struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Rules []struct {
		Resources     []string `yaml:"resources"`
		ResourceNames []string `yaml:"resourceNames"`
		Verbs         []string `yaml:"verbs"`
	} `yaml:"rules"`
	Spec struct {
		ConcurrencyPolicy string `yaml:"concurrencyPolicy"`
		JobTemplate       struct {
			Spec struct {
				Template struct {
					Spec struct {
						ServiceAccountName string `yaml:"serviceAccountName"`
						Volumes            []struct {
							Name string `yaml:"name"`
						} `yaml:"volumes"`
						Containers []struct {
							Image string   `yaml:"image"`
							Args  []string `yaml:"args"`
						} `yaml:"containers"`
					} `yaml:"spec"`
				} `yaml:"template"`
			} `yaml:"spec"`
		} `yaml:"jobTemplate"`
	} `yaml:"spec"`
}

func render(t *testing.T, values string) ([]obj, string, error) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(f, []byte(values), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("helm", "template", "r", ".", "-n", "platform", "-f", f).CombinedOutput()
	if err != nil {
		return nil, string(out), err
	}
	var objs []obj
	for _, doc := range strings.Split(string(out), "\n---") {
		var o obj
		if err := yaml.Unmarshal([]byte(doc), &o); err != nil {
			t.Fatal(err)
		}
		if o.Kind != "" {
			objs = append(objs, o)
		}
	}
	return objs, string(out), nil
}

func ofKind(objs []obj, kind string) []obj {
	var r []obj
	for _, o := range objs {
		if o.Kind == kind {
			r = append(r, o)
		}
	}
	return r
}

func TestRendersAForbidCronJobThatMountsEachClustersKubeconfig(t *testing.T) {
	// Arrange / Act
	objs, out, err := render(t, goodValues)

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	cj := ofKind(objs, "CronJob")
	if len(cj) != 1 {
		t.Fatalf("want 1 CronJob, got %d", len(cj))
	}
	if cj[0].Spec.ConcurrencyPolicy != "Forbid" {
		t.Errorf("concurrencyPolicy = %q, want Forbid", cj[0].Spec.ConcurrencyPolicy)
	}
	pod := cj[0].Spec.JobTemplate.Spec.Template.Spec
	if len(pod.Volumes) != 2 {
		t.Errorf("want one kubeconfig volume per cluster, got %d", len(pod.Volumes))
	}
	if pod.Containers[0].Image != "registry.example/kubectl:1.31" {
		t.Errorf("image = %q", pod.Containers[0].Image)
	}
	for _, want := range []string{"create token", "wl2", "wl3", "wl2-token-issuer", ".token"} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered output lacks %q", want)
		}
	}
}

func TestEachTargetGetsASecretScopedRole(t *testing.T) {
	// Arrange / Act
	objs, out, err := render(t, goodValues)

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	roles := ofKind(objs, "Role")
	if len(roles) != 2 {
		t.Fatalf("want a Role per target, got %d", len(roles))
	}
	for _, r := range roles {
		if len(r.Rules) != 1 || len(r.Rules[0].ResourceNames) != 1 || r.Rules[0].ResourceNames[0] != "kube-clusters" {
			t.Errorf("Role %s must be limited to the named Secret: %+v", r.Metadata.Name, r.Rules)
		}
		for _, v := range r.Rules[0].Verbs {
			if v != "get" && v != "patch" {
				t.Errorf("Role %s grants %q; only get/patch are needed", r.Metadata.Name, v)
			}
		}
	}
	if len(ofKind(objs, "RoleBinding")) != 2 {
		t.Error("want a RoleBinding per target")
	}
}

func TestRefusesIncompleteValues(t *testing.T) {
	cases := map[string]string{
		"no image":    strings.Replace(goodValues, "registry.example/kubectl", `""`, 1),
		"no clusters": "image: {repository: r, tag: t}\ntargets: [{namespace: a, secretName: s, workloadNamespace: a, serviceAccount: x}]\n",
		"no targets":  "image: {repository: r, tag: t}\nclusters: [{id: a, kubeconfigSecretRef: {name: n, key: k}}]\n",
	}
	for name, v := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			_, _, err := render(t, v)

			// Assert
			if err == nil {
				t.Error("helm template should fail")
			}
		})
	}
}
