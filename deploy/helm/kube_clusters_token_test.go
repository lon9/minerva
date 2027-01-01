package helm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The Platform services that reach workload clusters mount a projected ServiceAccount token the
// workload apiserver trusts (ADR-0097), so no long-lived credential is stored for them.
func TestPlatformChartsCanMountAProjectedWorkloadToken(t *testing.T) {
	charts := map[string]string{
		"application-admin": "deployment.yaml", "application-webhook": "deployment.yaml",
		"release-admin": "deployment.yaml", "build-admin": "deployment.yaml",
		"config-admin": "deployment.yaml", "workloadobs-admin": "deployment.yaml",
		"database-admin": "deployment.yaml", "kv-admin": "deployment.yaml", "routing-admin": "deployment.yaml",
		"function": "admin-deployment.yaml",
	}
	for chart, tmpl := range charts {
		t.Run(chart, func(t *testing.T) {
			// Arrange
			values, err := os.ReadFile(filepath.Join(chart, "values.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			deployment, err := os.ReadFile(filepath.Join(chart, "templates", tmpl))
			if err != nil {
				t.Fatal(err)
			}

			// Act / Assert
			if !strings.Contains(string(values), "\n  tokenAudiencePrefix: \"\"") {
				t.Error("values.yaml: kubeClusters.tokenAudiencePrefix must default to empty")
			}
			for _, want := range []string{"$k.tokenAudiencePrefix", "serviceAccountToken:", "/var/run/secrets/minerva-workload"} {
				if !strings.Contains(string(deployment), want) {
					t.Errorf("%s lacks %q", tmpl, want)
				}
			}
		})
	}
}
