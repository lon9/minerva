// audit-writer's ingest port is closed to everyone but the senders
// deploy/helm/audit-network-policies lists. A sender left out loses its audit
// events at the network, so the list is checked against what the releases
// actually render.
package stackvalues

import (
	"bytes"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const auditPolicyRelease = "audit-network-policies"

type renderedWorkload struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Spec struct {
		Template    podTemplate `yaml:"template"`
		JobTemplate struct {
			Spec struct {
				Template podTemplate `yaml:"template"`
			} `yaml:"spec"`
		} `yaml:"jobTemplate"`
		Ingress []struct {
			From []struct {
				NamespaceSelector struct {
					MatchLabels map[string]string `yaml:"matchLabels"`
				} `yaml:"namespaceSelector"`
				PodSelector struct {
					MatchLabels map[string]string `yaml:"matchLabels"`
				} `yaml:"podSelector"`
			} `yaml:"from"`
			Ports []struct {
				Port any `yaml:"port"` // a number or a port name
			} `yaml:"ports"`
		} `yaml:"ingress"`
	} `yaml:"spec"`
}

type podTemplate struct {
	Metadata struct {
		Labels map[string]string `yaml:"labels"`
	} `yaml:"metadata"`
	Spec struct {
		Containers []struct {
			Env []struct {
				Name      string `yaml:"name"`
				Value     string `yaml:"value"`
				ValueFrom any    `yaml:"valueFrom"`
			} `yaml:"env"`
		} `yaml:"containers"`
	} `yaml:"spec"`
}

func (p podTemplate) sendsAudit() bool {
	for _, c := range p.Spec.Containers {
		for _, e := range c.Env {
			if strings.HasSuffix(e.Name, "_AUDIT_WRITER_ADDR") && (e.Value != "" || e.ValueFrom != nil) {
				return true
			}
		}
	}
	return false
}

var renderedKinds = map[string]bool{"Deployment": true, "StatefulSet": true, "DaemonSet": true, "CronJob": true, "Job": true, "NetworkPolicy": true}

func renderRelease(t *testing.T, r release) []renderedWorkload {
	t.Helper()
	cmd := exec.Command("helm", "template", r.name, filepath.Join(helmChartsDir, r.chart),
		"--namespace", r.namespace, "-f", "_global.yaml", "-f", r.name+".yaml")
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template %s: %v\n%s", r.name, err, stderr.String())
	}
	var objs []renderedWorkload
	dec := yaml.NewDecoder(&out)
	for {
		var node yaml.Node
		err := dec.Decode(&node)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("decode %s: %v", r.name, err)
		}
		// Only these kinds are read: other objects' spec fields have other shapes.
		var head struct {
			Kind string `yaml:"kind"`
		}
		if err := node.Decode(&head); err != nil || !renderedKinds[head.Kind] {
			continue
		}
		var o renderedWorkload
		if err := node.Decode(&o); err != nil {
			t.Fatalf("decode %s %s: %v", r.name, head.Kind, err)
		}
		objs = append(objs, o)
	}
	return objs
}

func TestAuditNetworkPolicyAdmitsEveryReleaseThatSendsAuditEvents(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	// Arrange: who the policy admits to the ingest port.
	policyRelease, _ := execRelease(t, auditPolicyRelease)
	admitted := map[string]bool{}
	for _, o := range renderRelease(t, policyRelease) {
		for _, rule := range o.Spec.Ingress {
			if len(rule.Ports) != 1 || rule.Ports[0].Port != 9096 {
				continue
			}
			for _, from := range rule.From {
				admitted[from.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]+"/"+from.PodSelector.MatchLabels["app"]] = true
			}
		}
	}

	// Act: who sends, as rendered.
	senders := 0
	for _, r := range loadReleases(t) {
		for _, o := range renderRelease(t, r) {
			for _, pod := range []podTemplate{o.Spec.Template, o.Spec.JobTemplate.Spec.Template} {
				if !pod.sendsAudit() {
					continue
				}
				senders++
				ns := o.Metadata.Namespace
				if ns == "" {
					ns = r.namespace
				}
				// Assert
				if key := ns + "/" + pod.Metadata.Labels["app"]; !admitted[key] {
					t.Errorf("%s %s/%s sends audit events but the policy does not admit %q", r.name, o.Kind, o.Metadata.Name, key)
				}
			}
		}
	}
	if senders == 0 {
		t.Fatal("found no sender: the check no longer reads the releases' environment")
	}
	// Workload clusters' senders arrive through the Platform's Traefik.
	// (Traefik's Pods carry no `app` label.)
	if !admitted["traefik/"] {
		t.Error("the policy does not admit Traefik, the way in for a workload cluster's orchestrator")
	}
}

func TestAuditNetworkPolicyInstallsRightAfterTheWriter(t *testing.T) {
	for _, manifest := range [][]release{loadReleases(t)} {
		for i, r := range manifest {
			if r.name != "audit-writer" {
				continue
			}
			if i+1 >= len(manifest) || manifest[i+1].name != auditPolicyRelease || manifest[i+1].namespace != r.namespace {
				t.Errorf("%s must follow audit-writer in its namespace %s", auditPolicyRelease, r.namespace)
			}
		}
	}
}
