// Package routingcontrollerchart holds the Helm chart that deploys
// routing-controller into a workload cluster and a test that guards its
// required wiring.
package routingcontrollerchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"image.repository": "registry.example/minerva/routing-controller",
	"image.tag":        "v0.0.1",
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Rules []any `yaml:"rules"`
	Spec  struct {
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
				Volumes []struct {
					Name   string `yaml:"name"`
					Secret *struct {
						SecretName string `yaml:"secretName"`
					} `yaml:"secret"`
					HostPath *struct {
						Path string `yaml:"path"`
					} `yaml:"hostPath"`
				} `yaml:"volumes"`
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
	args := []string{"template", "routing-controller", ".", "--namespace", "paas-system"}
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
	return parse(t, out)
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

func TestRunsAsASingleNonRootReplicaWithTheMetricsPort(t *testing.T) {
	// Arrange / Act
	dep := find(t, render(t, baseSets()), "Deployment")
	spec := dep.Spec.Template.Spec
	c := spec.Containers[0]

	// Assert
	if spec.ServiceAccountName != "routing-controller" {
		t.Errorf("serviceAccountName = %q", spec.ServiceAccountName)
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
	if got := envMap(dep)["ROUTING_CONTROLLER_METRICS_ADDR"]; got != ":9094" {
		t.Errorf("metrics addr = %q", got)
	}
	if _, ok := envMap(dep)["ROUTING_CONTROLLER_ISSUER_NAME"]; ok {
		t.Error("the issuer name must be absent unless set, so the process default applies")
	}
}

func TestIssuerNameReachesTheProcess(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["issuerName"] = "letsencrypt-http01"

	// Act
	env := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	if env["ROUTING_CONTROLLER_ISSUER_NAME"] != "letsencrypt-http01" {
		t.Errorf("issuer = %q", env["ROUTING_CONTROLLER_ISSUER_NAME"])
	}
}

func TestReconcileConcurrencyReachesTheProcessOnlyWhenSet(t *testing.T) {
	// Arrange
	off := envMap(find(t, render(t, baseSets()), "Deployment"))
	sets := baseSets()
	sets["reconcileConcurrency.all"] = "4"
	sets["reconcileConcurrency.custom-domain"] = "8"

	// Act
	on := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	if _, ok := off["RECONCILE_CONCURRENCY"]; ok {
		t.Error("RECONCILE_CONCURRENCY must be absent when reconcileConcurrency is unset")
	}
	if on["RECONCILE_CONCURRENCY"] != "4" {
		t.Errorf("RECONCILE_CONCURRENCY = %q, want 4", on["RECONCILE_CONCURRENCY"])
	}
	if on["RECONCILE_CONCURRENCY_CUSTOM_DOMAIN"] != "8" {
		t.Errorf("RECONCILE_CONCURRENCY_CUSTOM_DOMAIN = %q, want 8", on["RECONCILE_CONCURRENCY_CUSTOM_DOMAIN"])
	}
}
