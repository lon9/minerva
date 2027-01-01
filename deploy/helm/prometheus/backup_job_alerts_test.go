package prometheuschart

import (
	"strings"
	"testing"
)

// The backup charts are installed by hand, outside the helmfile (ADR-0137). Without these rules a
// deployment that never installed them looks healthy: there is no series to go stale.
func TestPrometheusChart_BackupJobsThatDoNotExistAreAlertedWhereTheyBelong(t *testing.T) {
	const snapshot, replicator = "EtcdSnapshotMissing", "BackupReplicationMissing"
	for name, tc := range map[string]struct {
		args                     []string
		wantSnapshot, wantReplic bool
	}{
		"by default both are expected":      {nil, true, true},
		"a workload cluster has no replica": {[]string{"--set", "platformAlerts.enabled=false"}, true, false},
		"etcd someone else backs up":        {[]string{"--set", "backupJobAlerts.etcdSnapshot=false"}, false, true},
		"no off-cluster replica by choice":  {[]string{"--set", "backupJobAlerts.replicator=false"}, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			out := renderTemplate(t, tc.args...)

			if got := strings.Contains(out, "alert: "+snapshot); got != tc.wantSnapshot {
				t.Errorf("%s rendered = %v, want %v", snapshot, got, tc.wantSnapshot)
			}
			if got := strings.Contains(out, "alert: "+replicator); got != tc.wantReplic {
				t.Errorf("%s rendered = %v, want %v", replicator, got, tc.wantReplic)
			}
		})
	}
}
