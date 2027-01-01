package wire_test

import (
	"strings"
	"testing"
)

// A workload cluster's Prometheus names itself in every alert, since all of them reach one
// channel, and leaves out the capacity rules, which need the Platform's project-admin (ADR-0146).
func TestWorkloadPrometheusNamesItsClusterAndLeavesTheCapacityRulesOut(t *testing.T) {
	out := render(t, `mc_workload_values prometheus mc.example.com w1 amd64`)

	for _, want := range []string{"clusterID: w1\n", "platformAlerts:\n  enabled: false\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("the workload prometheus values have no %q:\n%s", want, out)
		}
	}
}
