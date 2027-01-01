package workloadclusterexample

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// Every host in the template must be one the Platform actually publishes
// (traefik dynamic routers); a typo here is a controller that cannot reach it.
var publishedHosts = map[string]bool{
	"hydra.minerva.example":     true,
	"workload.minerva.example":  true,
	"s3.minerva.example":        true,
	"iam-authz.minerva.example": true,
	"registry.minerva.example":  true,
	"nats.minerva.example":      true,
	"minerva.example":           true, // web entryPoint (gatewayURL, registry-admin RPC)
}

func TestTemplateOnlyUsesPublishedHostNames(t *testing.T) {
	// Arrange
	files, err := filepath.Glob("*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no template files: %v", err)
	}
	host := regexp.MustCompile(`([a-z0-9-]+(?:\.[a-z0-9-]+)*\.example)`)

	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		// Act
		for _, m := range host.FindAllString(string(data), -1) {
			// Assert
			if publishedHosts[m] {
				continue
			}
			if regexp.MustCompile(`^CLUSTER_ID\.apps\.minerva\.example$`).MatchString(m) || m == "apps.minerva.example" {
				continue
			}
			t.Errorf("%s: host %q is not a published name", f, m)
		}
	}
}

// A Project is placed on a cluster when it is created, before anyone knows whether it will use
// Functions or Databases, so every workload cluster that accepts new Projects runs Knative
// Serving and the orchestrator's Function reconciler (ADR-0108).
func TestOrchestratorTemplateEnablesKnativeAndFlagger(t *testing.T) {
	raw, err := os.ReadFile("orchestrator.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, want := range []string{`knativeEnabled: true`, `flaggerEnabled: true`} {
		if !regexp.MustCompile(`(?m)^\s+` + want + `$`).MatchString(s) {
			t.Errorf("orchestrator.yaml lacks %q", want)
		}
	}
}
