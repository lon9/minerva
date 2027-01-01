package stackvalues

import "testing"

// workloadobs-admin records denied permission checks (ADR-0133) through audit-writer, which
// binds sourceService to the service_name bootstrap.sh registers (`workloadobs`).
func TestWorkloadobsAdminRecordsDeniedChecksThroughAuditWriter(t *testing.T) {
	_, v := execRelease(t, "workloadobs-admin")
	if got := lookup(v, "audit.writerAddr"); got != "audit-writer.audit.svc.cluster.local:9096" {
		t.Errorf("workloadobs-admin audit.writerAddr = %q", got)
	}
	if got := lookup(v, "audit.sourceService"); got != "workloadobs" {
		t.Errorf("workloadobs-admin audit.sourceService = %q, want workloadobs (audit-writer compares it with the registered service_name)", got)
	}
}
