package workloadrbac

import "testing"

// database-admin ensures the Environment CRD of the Environment a Database is created in
// (pkg/envensure: Get, then Create when absent), like the other admin services that share it.
// Found on the Kind stack: without this rule every Database RPC failed with Internal.
func TestDatabaseAdminMayGetAndCreateEnvironments(t *testing.T) {
	// Arrange / Act
	got := grants(t, loadAll(t), "ClusterRole", "database-admin")

	// Assert
	requireGrants(t, got, "paas.dev/environments", "get", "create")
}

// The ServiceAccount lives where the database-admin chart runs (the Namespace Traefik's
// routers.yml dials, database.svc), not in the platform namespace; a binding that names the
// wrong namespace grants nothing and only shows up as a Forbidden at the first RPC.
func TestDatabaseAdminBindingsNameTheServiceAccountInItsOwnNamespace(t *testing.T) {
	// Arrange / Act
	ms := loadAll(t)

	// Assert
	seen := 0
	for _, m := range ms {
		isBinding := m.Kind == "ClusterRoleBinding" || m.Kind == "RoleBinding"
		if !isBinding || (m.Metadata.Name != "database-admin" && m.Metadata.Name != "database-admin-usage") {
			continue
		}
		seen++
		if len(m.Subjects) != 1 || m.Subjects[0].Name != "database-admin" || m.Subjects[0].Namespace != "database" {
			t.Errorf("%s %s subjects = %+v, want database/database-admin", m.Kind, m.Metadata.Name, m.Subjects)
		}
	}
	if seen != 2 {
		t.Errorf("found %d database-admin bindings, want 2", seen)
	}
	for _, m := range ms {
		if m.Kind == "ServiceAccount" && m.Metadata.Name == "database-admin" && m.Metadata.Namespace != "database" {
			t.Errorf("ServiceAccount database-admin namespace = %q, want database", m.Metadata.Namespace)
		}
	}
}

func TestDatabaseAdminNamespaceFollowsValues(t *testing.T) {
	// Arrange / Act
	ms := render(t, "components.database=true", "databaseNamespace=ns-db")

	// Assert
	for _, m := range ms {
		if m.Kind == "ServiceAccount" && m.Metadata.Name == "database-admin" && m.Metadata.Namespace != "ns-db" {
			t.Errorf("ServiceAccount namespace = %q, want ns-db", m.Metadata.Namespace)
		}
	}
}
