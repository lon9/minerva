package workloadrbac

import "testing"

// kv-admin ensures the Environment CRD of the Environment a KVStore is created in
// (pkg/envensure), like the other admin services that share it.
func TestKVAdminMayGetAndCreateEnvironments(t *testing.T) {
	got := grants(t, loadAll(t), "ClusterRole", "kv-admin")

	requireGrants(t, got, "paas.dev/environments", "get", "create")
}

// kv-admin owns the KVStore lifecycle and the Secrets that carry its password, ACL and
// certificates (ADR-0154). It lists ConfigRevisions only to name the ones that reference a
// KVStore, and takes a Lease per name (ADR-0130).
func TestKVAdminGrantsExactlyWhatTheServiceUses(t *testing.T) {
	got := grants(t, loadAll(t), "ClusterRole", "kv-admin")

	requireGrants(t, got, "paas.dev/kvstores", "get", "list", "create", "update", "patch", "delete")
	requireGrants(t, got, "paas.dev/configrevisions", "list")
	requireGrants(t, got, "coordination.k8s.io/leases", "get", "create", "update", "delete")
	// Writes only: the reads are bound per Environment Namespace (env-secret-reader-kv-admin).
	requireGrants(t, got, "/secrets", "create", "update", "delete")
	for _, verb := range []string{"get", "list", "watch"} {
		if got["/secrets"][verb] {
			t.Errorf("kv-admin ClusterRole can %s Secrets in every Namespace", verb)
		}
	}
}

// The ServiceAccount lives where the kv-admin chart runs (the Namespace Traefik's routers dial,
// kv.svc), not in the platform namespace.
func TestKVAdminBindingNamesTheServiceAccountInItsOwnNamespace(t *testing.T) {
	ms := loadAll(t)

	seen := 0
	for _, m := range ms {
		if m.Kind != "ClusterRoleBinding" || m.Metadata.Name != "kv-admin" {
			continue
		}
		seen++
		if len(m.Subjects) != 1 || m.Subjects[0].Name != "kv-admin" || m.Subjects[0].Namespace != "kv" {
			t.Errorf("ClusterRoleBinding subjects = %+v, want kv/kv-admin", m.Subjects)
		}
	}
	if seen != 1 {
		t.Errorf("found %d kv-admin ClusterRoleBindings, want 1", seen)
	}
}

func TestKVAdminNamespaceFollowsValues(t *testing.T) {
	ms := render(t, "components.kv=true", "kvNamespace=ns-kv")

	for _, m := range ms {
		if m.Kind == "ServiceAccount" && m.Metadata.Name == "kv-admin" && m.Metadata.Namespace != "ns-kv" {
			t.Errorf("ServiceAccount namespace = %q, want ns-kv", m.Metadata.Namespace)
		}
	}
}
