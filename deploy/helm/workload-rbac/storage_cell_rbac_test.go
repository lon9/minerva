package workloadrbac

import (
	"slices"
	"testing"
)

// storage-controller and storage-admin build their S3/STS clients from StorageCells and the
// Secret each one names (ADR-0148). The cells are cluster-scoped; the Secret is read in one
// Namespace, by name, never cluster-wide (TestNoClusterRoleBindingGrantsSecretReadsClusterWide).
func TestStorageServicesReadStorageCells(t *testing.T) {
	ms := render(t, "components.storage=true")

	// controller: informer (get, list, watch); admin: reads through the API each call.
	requireGrants(t, grants(t, ms, "ClusterRole", "storage-controller"), "paas.dev/storagecells", "get", "list", "watch")
	requireGrants(t, grants(t, ms, "ClusterRole", "storage-admin"), "paas.dev/storagecells", "get", "list")
	for _, name := range []string{"storage-controller", "storage-admin"} {
		for verb := range grants(t, ms, "ClusterRole", name)["paas.dev/storagecells"] {
			if slices.Contains(writeVerbs, verb) {
				t.Errorf("%s may %s storagecells; the operator owns them", name, verb)
			}
		}
	}
}

func TestStorageServicesReadOnlyTheCellCredentialsSecret(t *testing.T) {
	ms := render(t, "components.storage=true")

	var role *manifest
	for i, m := range ms {
		if m.Kind == "Role" && m.Metadata.Name == "storage-cell-secret-reader" {
			role = &ms[i]
		}
	}
	if role == nil {
		t.Fatal("no Role storage-cell-secret-reader rendered")
	}
	if role.Metadata.Namespace != "storage" {
		t.Errorf("Role namespace = %q, want the cell Secret's namespace (storage)", role.Metadata.Namespace)
	}
	if len(role.Rules) != 1 {
		t.Fatalf("rules = %+v, want one", role.Rules)
	}
	r := role.Rules[0]
	if !slices.Equal(r.Resources, []string{"secrets"}) || !slices.Equal(r.Verbs, []string{"get"}) ||
		!slices.Equal(r.ResourceNames, []string{"storage-cell-default"}) {
		t.Errorf("rule = %+v, want get on secrets/storage-cell-default only", r)
	}

	var subjects []string
	for _, m := range ms {
		if m.Kind == "RoleBinding" && m.RoleRef.Name == "storage-cell-secret-reader" {
			for _, s := range m.Subjects {
				subjects = append(subjects, s.Name)
			}
		}
	}
	slices.Sort(subjects)
	if !slices.Equal(subjects, []string{"storage-admin", "storage-controller"}) {
		t.Errorf("bound to %v, want storage-admin and storage-controller", subjects)
	}
}

// The Role follows the chart value, so a cell Secret kept elsewhere is readable too.
func TestCellSecretRoleFollowsTheValues(t *testing.T) {
	ms := render(t, "components.storage=true", "storageCellSecret.name=cell-x", "storageCellSecret.namespace=paas-storage")
	for _, m := range ms {
		if m.Kind == "Role" && m.Metadata.Name == "storage-cell-secret-reader" {
			if m.Metadata.Namespace != "paas-storage" || !slices.Equal(m.Rules[0].ResourceNames, []string{"cell-x"}) {
				t.Errorf("Role = %+v", m)
			}
			return
		}
	}
	t.Fatal("no Role storage-cell-secret-reader rendered")
}
