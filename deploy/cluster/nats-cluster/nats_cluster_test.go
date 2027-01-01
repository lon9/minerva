// Package natscluster pins the values of a dedicated NATS cluster.
package natscluster

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

func TestValuesTurnTheClientServiceIntoALoadBalancerWithoutPubsubAdminPeers(t *testing.T) {
	// Arrange
	args := []string{"template", "nats-tenant", "../../helm/nats-tenant", "-n", "nats-tenant", "-f", "nats-tenant-values.yaml",
		"--set", "image.repository=r/nats", "--set", "image.tag=1", "--set", "authSecretName=a",
		"--set", "storage.size=1Gi", "--set", "storage.storageClassName=s", "--set", "tls.secretName=t",
		"--set", "reloader.image.repository=r/reloader", "--set", "reloader.image.tag=1",
		"--set", "metrics.image.repository=r/exporter", "--set", "metrics.image.tag=1",
		"--set", "networkPolicy.clientFrom[0].ipBlock.cidr=203.0.113.0/24"}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("helm", args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	// Act
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\n%s", err, stderr.String())
	}

	// Assert
	out := stdout.String()
	for _, want := range []string{"type: LoadBalancer", "ipBlock", "name: metrics", "port: 7777", "kubernetes.io/metadata.name: monitoring"} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart lacks %q", want)
		}
	}
	if strings.Contains(out, "app: pubsub-admin") {
		t.Error("a dedicated NATS cluster has no pubsub-admin to admit")
	}
}

func TestPrometheusValues_ScrapeTheNATSPodsAndNameTheCluster(t *testing.T) {
	// Arrange
	cmd := exec.Command("helm", "template", "prometheus", "../../helm/prometheus", "-f", "prometheus-values.yaml",
		"--set", "alertmanager.receiver.type=discord",
		"--set", "alertmanager.receiver.webhookSecret.name=alertmanager-webhook")

	// Act
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}

	// Assert
	rendered := string(out)
	if !strings.Contains(rendered, "minerva_cluster: \"nats\"") {
		t.Error("alerts do not carry minerva_cluster=nats")
	}
	for _, job := range []string{"kube-state-metrics", "cert-manager", "kubelet-cadvisor", "iam-nodeagent"} {
		if strings.Contains(rendered, "job_name: \""+job+"\"") || strings.Contains(rendered, "job_name: "+job) {
			t.Errorf("job %s is scraped but a NATS cluster does not run it", job)
		}
	}
	if !strings.Contains(rendered, "annotated-pods") {
		t.Error("the annotated-pods job (the exporter's pods) is missing")
	}
	if strings.Contains(rendered, "cluster-capacity-alerts.yml") {
		t.Error("Platform-only rules are loaded on a NATS cluster")
	}
}
