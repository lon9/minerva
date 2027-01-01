// Package clickhousechart holds the Helm chart for the Audit Log Service's
// ClickHouse (ADR-0044) and a test that guards the topology and the keeping of
// credentials out of the chart.
package clickhousechart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"image.repository":                      "registry.example/clickhouse-server",
	"image.tag":                             "26.9-alpine",
	"keeper.image.repository":               "registry.example/clickhouse-keeper",
	"keeper.image.tag":                      "26.9-alpine",
	"storage.size":                          "200Gi",
	"storage.storageClassName":              "fast",
	"keeper.storage.storageClassName":       "fast",
	"usersSecretName":                       "clickhouse-users",
	"distributedDDL.passwordSecretRef.name": "clickhouse-ddl",
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Data map[string]string `yaml:"data"`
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
					Env []struct {
						Name      string         `yaml:"name"`
						Value     string         `yaml:"value"`
						ValueFrom map[string]any `yaml:"valueFrom"`
					} `yaml:"env"`
				} `yaml:"containers"`
				Volumes []struct {
					Name   string `yaml:"name"`
					Secret *struct {
						SecretName string `yaml:"secretName"`
					} `yaml:"secret"`
				} `yaml:"volumes"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "clickhouse", ".", "--namespace", "clickhouse"}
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

func find(t *testing.T, objs []k8sObject, kind, name string) k8sObject {
	t.Helper()
	for _, o := range objs {
		if o.Kind == kind && o.Metadata.Name == name {
			return o
		}
	}
	t.Fatalf("no %s %s rendered", kind, name)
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

func TestRunsTwoReplicasWithAThreeNodeKeeperEnsemble(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())

	// Assert
	if got := find(t, objs, "StatefulSet", "clickhouse").Spec.Replicas; got != 2 {
		t.Errorf("clickhouse replicas = %d, want 2 (1 shard x 2 replicas, ADR-0044)", got)
	}
	if got := find(t, objs, "StatefulSet", "keeper").Spec.Replicas; got != 3 {
		t.Errorf("keeper replicas = %d, want 3", got)
	}
}

func TestRefusesAnEvenKeeperEnsemble(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["keeper.replicas"] = "2"

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err == nil {
		t.Fatalf("rendered a 2-node Raft ensemble, which tolerates no failure:\n%s", out)
	}
}

func TestClusterConfigListsEveryReplicaAndKeeper(t *testing.T) {
	// Arrange / Act
	conf := find(t, render(t, baseSets()), "ConfigMap", "clickhouse-config").Data

	// Assert
	for _, want := range []string{
		"clickhouse-0.clickhouse-headless.clickhouse.svc",
		"clickhouse-1.clickhouse-headless.clickhouse.svc",
		"keeper-2.keeper-headless.clickhouse.svc",
		"<cluster>audit</cluster>",
		`<replica from_env="POD_NAME"/>`,
	} {
		if !strings.Contains(conf["cluster.xml"]+conf["keeper.xml"], want) {
			t.Errorf("config is missing %q", want)
		}
	}
}

func TestNoPasswordIsWrittenIntoTheConfigMap(t *testing.T) {
	// Arrange / Act
	conf := find(t, render(t, baseSets()), "ConfigMap", "clickhouse-config").Data

	// Assert
	for name, body := range conf {
		if strings.Contains(body, "<password>") {
			t.Errorf("%s has a literal <password>; it must come from the environment", name)
		}
	}
	if !strings.Contains(conf["cluster.xml"], `<password from_env="DDL_PASSWORD"/>`) {
		t.Error("cluster.xml does not read the ON CLUSTER DDL password from the environment")
	}
}

func TestUsersAndDDLPasswordComeFromExistingSecrets(t *testing.T) {
	// Arrange / Act
	pod := find(t, render(t, baseSets()), "StatefulSet", "clickhouse").Spec.Template.Spec

	// Assert
	var usersFromSecret bool
	for _, v := range pod.Volumes {
		if v.Name == "users" && v.Secret != nil && v.Secret.SecretName == "clickhouse-users" {
			usersFromSecret = true
		}
	}
	if !usersFromSecret {
		t.Errorf("volumes = %+v, want users from Secret clickhouse-users", pod.Volumes)
	}
	var ddlFromSecret bool
	for _, e := range pod.Containers[0].Env {
		if e.Name == "DDL_PASSWORD" && e.ValueFrom["secretKeyRef"] != nil && e.Value == "" {
			ddlFromSecret = true
		}
	}
	if !ddlFromSecret {
		t.Errorf("env = %+v, want DDL_PASSWORD from a secretKeyRef", pod.Containers[0].Env)
	}
}

func TestOnlyListedClientsReachNativeAndHTTPPorts(t *testing.T) {
	// Arrange / Act
	closed := find(t, render(t, baseSets()), "NetworkPolicy", "clickhouse")
	sets := baseSets()
	sets["networkPolicy.clientFrom[0].podSelector.matchLabels.app"] = "audit-writer"
	open := find(t, render(t, sets), "NetworkPolicy", "clickhouse")

	// Assert
	if len(closed.Spec.Ingress) != 1 {
		t.Errorf("ingress = %+v, want only the replica/keeper rule without clientFrom", closed.Spec.Ingress)
	}
	if len(open.Spec.Ingress) != 2 || len(open.Spec.Ingress[1].Ports) != 2 {
		t.Errorf("ingress = %+v, want a client rule on 9000 and 8123", open.Spec.Ingress)
	}
}
