package workloadrbac

import "testing"

// The orchestrator's VolumeReconciler creates, grows and deletes the PVC of each Volume and
// writes the Volume's status and finalizer (ADR-0176). It never creates or deletes a Volume:
// that is the Application Service's.
func TestOrchestratorGrantsExactlyWhatTheVolumeReconcilerUses(t *testing.T) {
	got := grants(t, loadAll(t), "ClusterRole", "orchestrator")

	requireGrants(t, got, "paas.dev/volumes", "get", "list", "watch", "update")
	requireGrants(t, got, "paas.dev/volumes/status", "get", "update")
	requireGrants(t, got, "paas.dev/volumes/finalizers", "update")
	requireGrants(t, got, "/persistentvolumeclaims", "get", "list", "watch", "create", "update", "delete")
	for _, verb := range []string{"create", "delete"} {
		if got["paas.dev/volumes"][verb] {
			t.Errorf("orchestrator can %s Volumes; only the Application Service may", verb)
		}
	}
}

// The Application Service creates, grows and deletes Volume CRDs and lists them across the
// Project's Environments for the per-Project count; it never touches the PVC (ADR-0176).
func TestApplicationAdminManagesVolumesButNotClaims(t *testing.T) {
	got := grants(t, loadAll(t), "ClusterRole", "application-admin")

	requireGrants(t, got, "paas.dev/volumes", "get", "list", "create", "update", "delete")
	if len(got["/persistentvolumeclaims"]) > 0 {
		t.Errorf("application-admin can reach PVCs (%v); only the Orchestrator may", got["/persistentvolumeclaims"])
	}
	if len(got["paas.dev/volumes/status"]) > 0 {
		t.Errorf("application-admin can write Volume status; only the Orchestrator may")
	}
}
