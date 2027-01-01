package helm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// leaderElectedControllers are the controller charts whose process serves /metrics
// from every replica (crdmetrics.MetricsServer.NeedLeaderElection is false), so the
// metrics port is a valid liveness and readiness signal for a standby replica too.
var leaderElectedControllers = []string{"orchestrator", "build-controller", "routing-controller", "storage-controller"}

func TestControllersProbeTheMetricsPort(t *testing.T) {
	for _, c := range leaderElectedControllers {
		t.Run(c, func(t *testing.T) {
			// Arrange
			d, err := os.ReadFile(filepath.Join(c, "templates", "deployment.yaml"))
			if err != nil {
				t.Fatal(err)
			}

			// Assert
			for _, probe := range []string{"readinessProbe:", "livenessProbe:"} {
				_, after, ok := strings.Cut(string(d), probe)
				if !ok {
					t.Fatalf("%s: deployment lacks %s", c, probe)
				}
				if !strings.Contains(after[:min(len(after), 80)], "tcpSocket:") {
					t.Errorf("%s: %s is not a tcpSocket probe", c, probe)
				}
			}
		})
	}
}

func TestControllersShipADisruptionBudgetForReplicatedRuns(t *testing.T) {
	for _, c := range leaderElectedControllers {
		t.Run(c, func(t *testing.T) {
			// Arrange
			p, err := os.ReadFile(filepath.Join(c, "templates", "pdb.yaml"))
			if err != nil {
				t.Fatalf("%s: %v", c, err)
			}
			v, _ := os.ReadFile(filepath.Join(c, "values.yaml"))

			// Assert
			if !strings.Contains(string(p), "gt (int .Values.replicas) 1") {
				t.Errorf("%s: the budget must apply only when more than one replica runs (a budget on a single replica blocks node drains)", c)
			}
			if !strings.Contains(string(v), "\npodDisruptionBudget:") {
				t.Errorf("%s: values.yaml lacks podDisruptionBudget", c)
			}
		})
	}
}
