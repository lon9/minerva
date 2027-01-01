// Package natschart holds the Helm chart for the platform-internal NATS
// JetStream cluster and a test that guards the settings its durability
// depends on (ADR-0045 Decision 2, ADR-0090).
package natschart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"image.repository":         "registry.example/nats",
	"image.tag":                "2.15-alpine",
	"storage.size":             "10Gi",
	"storage.storageClassName": "fast",
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Data map[string]string `yaml:"data"`
	Spec struct {
		Replicas             int `yaml:"replicas"`
		VolumeClaimTemplates []struct {
			Spec struct {
				Resources struct {
					Requests map[string]string `yaml:"requests"`
				} `yaml:"resources"`
			} `yaml:"spec"`
		} `yaml:"volumeClaimTemplates"`
		Ingress []struct {
			Ports []struct {
				Port int `yaml:"port"`
			} `yaml:"ports"`
		} `yaml:"ingress"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "nats", ".", "--namespace", "nats"}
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

func TestRunsThreeReplicasWithPersistentStorage(t *testing.T) {
	// Arrange / Act
	sts := find(t, render(t, baseSets()), "StatefulSet")

	// Assert
	if sts.Spec.Replicas != 3 {
		t.Errorf("replicas = %d, want 3: R3 streams need a 3-node quorum (ADR-0090)", sts.Spec.Replicas)
	}
	if len(sts.Spec.VolumeClaimTemplates) != 1 ||
		sts.Spec.VolumeClaimTemplates[0].Spec.Resources.Requests["storage"] != "10Gi" {
		t.Errorf("want one 10Gi claim for the JetStream store, got %+v", sts.Spec.VolumeClaimTemplates)
	}
}

func TestConfigFsyncsEveryWriteAndRoutesToEveryReplica(t *testing.T) {
	// Arrange / Act
	conf := find(t, render(t, baseSets()), "ConfigMap").Data["nats.conf"]

	// Assert
	if !strings.Contains(conf, "sync_interval: always") {
		t.Errorf("sync_interval: always is missing; acknowledged messages can be lost on a crash (ADR-0045 Decision 2):\n%s", conf)
	}
	for _, i := range []string{"0", "1", "2"} {
		want := "nats://nats-" + i + ".nats-headless.nats.svc:6222"
		if !strings.Contains(conf, want) {
			t.Errorf("routes do not name %s:\n%s", want, conf)
		}
	}
}

func TestClientPortIsClosedUntilClientsAreListed(t *testing.T) {
	// Arrange / Act
	closed := find(t, render(t, baseSets()), "NetworkPolicy")
	sets := baseSets()
	sets["networkPolicy.clientFrom[0].podSelector.matchLabels.app"] = "iam-admin"
	open := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	hasClient := func(o k8sObject) bool {
		for _, in := range o.Spec.Ingress {
			for _, p := range in.Ports {
				if p.Port == 4222 {
					return true
				}
			}
		}
		return false
	}
	if hasClient(closed) {
		t.Error("client port is open with no clientFrom configured")
	}
	if !hasClient(open) {
		t.Error("client port is closed although clientFrom lists a client")
	}
}

func TestSingleReplicaRunsStandaloneSoJetStreamStarts(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["replicas"] = "1"

	// Act
	conf := find(t, render(t, sets), "ConfigMap").Data["nats.conf"]

	// Assert: a lone node that waits for routes to itself never elects a JetStream meta leader.
	if strings.Contains(conf, "cluster {") {
		t.Errorf("a single replica must not declare a cluster block:\n%s", conf)
	}
	if !strings.Contains(conf, "sync_interval: always") {
		t.Errorf("sync_interval: always is missing:\n%s", conf)
	}
}
