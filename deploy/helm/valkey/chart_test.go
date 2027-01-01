// Package valkeychart holds the Helm chart for the IAM authorization L2 cache
// (ADR-0032) and a test that guards its cache-only posture.
package valkeychart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"image.repository": "registry.example/valkey",
	"image.tag":        "9-alpine",
}

type k8sObject struct {
	Kind string `yaml:"kind"`
	Spec struct {
		Replicas int `yaml:"replicas"`
		Ingress  []struct {
			Ports []struct {
				Port int `yaml:"port"`
			} `yaml:"ports"`
		} `yaml:"ingress"`
		Template struct {
			Spec struct {
				Containers []struct {
					Args      []string `yaml:"args"`
					Resources struct {
						Limits map[string]string `yaml:"limits"`
					} `yaml:"resources"`
				} `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "valkey", ".", "--namespace", "valkey"}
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

func TestRunsAsASingleEvictingCacheWithoutPersistence(t *testing.T) {
	// Arrange / Act
	dep := find(t, render(t, baseSets()), "Deployment")

	// Assert
	if dep.Spec.Replicas != 1 {
		t.Errorf("replicas = %d, want 1: a second replica is a second cold cache", dep.Spec.Replicas)
	}
	args := strings.Join(dep.Spec.Template.Spec.Containers[0].Args, " ")
	for _, want := range []string{"--maxmemory 256mb", "--maxmemory-policy allkeys-lru", "--appendonly no"} {
		if !strings.Contains(args, want) {
			t.Errorf("args %q are missing %q", args, want)
		}
	}
}

func TestClientPortIsClosedUntilClientsAreListed(t *testing.T) {
	// Arrange / Act
	closed := find(t, render(t, baseSets()), "NetworkPolicy")
	sets := baseSets()
	sets["networkPolicy.clientFrom[0].podSelector.matchLabels.app"] = "iam-authz"
	open := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	if len(closed.Spec.Ingress) != 0 {
		t.Errorf("ingress = %+v, want none without clientFrom", closed.Spec.Ingress)
	}
	if len(open.Spec.Ingress) != 1 || open.Spec.Ingress[0].Ports[0].Port != 6379 {
		t.Errorf("ingress = %+v, want one rule on 6379", open.Spec.Ingress)
	}
}
