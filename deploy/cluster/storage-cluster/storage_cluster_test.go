// Package storagecluster pins the manifests of a dedicated Storage cluster.
package storagecluster

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func readDocs(t *testing.T, path string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var docs []map[string]any
	for {
		var d map[string]any
		if err := dec.Decode(&d); errors.Is(err, io.EOF) {
			return docs
		} else if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, d)
	}
}

func TestS3Ingress_RoutesTheHostToTheSeaweedfsServiceOverTLS(t *testing.T) {
	// Arrange / Act
	docs := readDocs(t, "s3-ingress.yaml")

	// Assert
	var cert, route map[string]any
	for _, d := range docs {
		switch d["kind"] {
		case "Certificate":
			cert = d
		case "IngressRoute":
			route = d
		}
	}
	if cert == nil || route == nil {
		t.Fatalf("want a Certificate and an IngressRoute, got %v", docs)
	}
	raw, _ := yaml.Marshal(route)
	for _, want := range []string{"websecure", "seaweedfs-s3", "8333", "secretName: storage-s3-tls"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("IngressRoute lacks %q:\n%s", want, raw)
		}
	}
	if strings.Contains(string(raw), "middlewares") {
		t.Error("the S3 route must carry no middleware: SigV4 covers the headers and objects stream through")
	}
	craw, _ := yaml.Marshal(cert)
	if !strings.Contains(string(craw), "secretName: storage-s3-tls") {
		t.Errorf("Certificate must issue into the Secret the route reads:\n%s", craw)
	}
}

func TestSeaweedfsValues_AdmitOnlyTraefikToTheS3Port(t *testing.T) {
	// Arrange
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	cmd := exec.Command("helm", "template", "x", "../../helm/seaweedfs",
		"-f", "seaweedfs-values.yaml", "--set", "allowedOrigin=https://console.example")
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr

	// Act
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\n%s", err, stderr.String())
	}

	// Assert: no Platform namespace appears in a cluster that does not have them
	for _, ns := range []string{"registry", "build", "postgres"} {
		if strings.Contains(out.String(), `kubernetes.io/metadata.name: "`+ns+`"`) {
			t.Errorf("NetworkPolicy names the Platform namespace %q", ns)
		}
	}
	if !strings.Contains(out.String(), `kubernetes.io/metadata.name: "traefik"`) {
		t.Error("NetworkPolicy does not admit Traefik")
	}
}

func TestPrometheusValues_ScrapeOnlyWhatAStorageClusterRunsAndNameTheCluster(t *testing.T) {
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
	if !strings.Contains(rendered, "minerva_cluster: \"storage\"") {
		t.Error("alerts do not carry minerva_cluster=storage")
	}
	for _, job := range []string{"kube-state-metrics", "cert-manager", "kubelet-cadvisor", "iam-nodeagent"} {
		if strings.Contains(rendered, "job_name: \""+job+"\"") || strings.Contains(rendered, "job_name: "+job) {
			t.Errorf("job %s is scraped but a Storage cluster does not run it", job)
		}
	}
	for _, want := range []string{"annotated-pods", "seaweedfs-disk-alerts.yml"} {
		if !strings.Contains(rendered, want) {
			t.Errorf("rendered chart lacks %q", want)
		}
	}
	if strings.Contains(rendered, "cluster-capacity-alerts.yml") {
		t.Error("platform-only rules are loaded in the Storage cluster")
	}
}
