package rbac_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/rbac"
)

func entries(pairs ...any) []rbac.CatalogEntry {
	var out []rbac.CatalogEntry
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, rbac.CatalogEntry{
			PermissionKey: pairs[i].(string),
			BitIndex:      pairs[i+1].(int),
		})
	}
	return out
}

func TestNewCatalog_acceptsUniqueEntries(t *testing.T) {
	// Arrange
	entries := entries("application.deploy", 0, "application.view", 1)

	// Act
	_, err := rbac.NewCatalog(entries)

	// Assert
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
}

func TestNewCatalog_rejectsDuplicateBitIndex(t *testing.T) {
	// Arrange: two different permission_keys must never share a bit_index (5章 UNIQUE(bit_index))
	entries := entries("application.deploy", 0, "application.view", 0)

	// Act
	_, err := rbac.NewCatalog(entries)

	// Assert
	if err == nil {
		t.Fatalf("expected error for duplicate bit_index, got nil")
	}
}

func TestNewCatalog_rejectsDuplicatePermissionKey(t *testing.T) {
	// Arrange
	entries := entries("application.deploy", 0, "application.deploy", 1)

	// Act
	_, err := rbac.NewCatalog(entries)

	// Assert
	if err == nil {
		t.Fatalf("expected error for duplicate permission_key, got nil")
	}
}

func TestCatalog_ToPermissionSet_setsCorrespondingBits(t *testing.T) {
	// Arrange
	cat, err := rbac.NewCatalog(entries("application.deploy", 0, "application.view", 5))
	if err != nil {
		t.Fatalf("unexpected error building catalog: %v", err)
	}

	// Act
	ps, err := cat.ToPermissionSet([]string{"application.deploy", "application.view"})

	// Assert
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ps.HasBit(0) || !ps.HasBit(5) {
		t.Fatalf("expected bits 0 and 5 to be set")
	}
}

func TestCatalog_PermissionSetForServices_returnsOnlyPermissionsOfTheGivenServices(t *testing.T) {
	// Arrange: ADR-0100 masks a service's permissions as a unit, so the catalog
	// must be able to say which bits belong to which registering service.
	cat, err := rbac.NewCatalog([]rbac.CatalogEntry{
		{Service: "storage", PermissionKey: "storage.buckets.read", BitIndex: 0},
		{Service: "storage", PermissionKey: "storage.buckets.create", BitIndex: 1},
		{Service: "project", PermissionKey: "project.projects.read", BitIndex: 2},
		{Service: "config", PermissionKey: "config.config.read", BitIndex: 3},
	})
	if err != nil {
		t.Fatalf("unexpected error building catalog: %v", err)
	}

	// Act
	ps := cat.PermissionSetForServices([]string{"storage", "config", "no-such-service"})

	// Assert
	got := cat.Keys(ps)
	want := []string{"config.config.read", "storage.buckets.create", "storage.buckets.read"}
	if len(got) != len(want) {
		t.Fatalf("got keys %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got keys %v, want %v", got, want)
		}
	}
}

func TestCatalog_PermissionSetForServices_noServicesYieldsEmptySet(t *testing.T) {
	// Arrange
	cat, _ := rbac.NewCatalog([]rbac.CatalogEntry{{Service: "storage", PermissionKey: "storage.buckets.read", BitIndex: 0}})

	// Act
	ps := cat.PermissionSetForServices(nil)

	// Assert
	if !ps.IsEmpty() {
		t.Fatalf("expected an empty set, got keys %v", cat.Keys(ps))
	}
}

func TestCatalog_ToPermissionSet_unknownKeyReturnsError(t *testing.T) {
	// Arrange
	cat, _ := rbac.NewCatalog(entries("application.deploy", 0))

	// Act
	_, err := cat.ToPermissionSet([]string{"application.unknown"})

	// Assert
	if err == nil {
		t.Fatalf("expected error for unknown permission_key, got nil")
	}
}

func TestCatalog_ToPermissionSet_emptyKeysReturnsEmptySet(t *testing.T) {
	// Arrange
	cat, _ := rbac.NewCatalog(entries("application.deploy", 0))

	// Act
	ps, err := cat.ToPermissionSet(nil)

	// Assert
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ps.HasBit(0) {
		t.Fatalf("expected empty PermissionSet for no keys")
	}
}

func TestCatalog_Allows_reflectsGrantedBit(t *testing.T) {
	// Arrange
	cat, _ := rbac.NewCatalog(entries("application.deploy", 0, "application.view", 1))
	ps, _ := cat.ToPermissionSet([]string{"application.deploy"})

	// Act
	allowedDeploy, err1 := cat.Allows(ps, "application.deploy")
	allowedView, err2 := cat.Allows(ps, "application.view")

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatalf("unexpected errors: %v, %v", err1, err2)
	}
	if !allowedDeploy {
		t.Fatalf("expected application.deploy to be allowed")
	}
	if allowedView {
		t.Fatalf("expected application.view to not be allowed")
	}
}

func TestCatalog_Allows_unknownKeyReturnsError(t *testing.T) {
	// Arrange
	cat, _ := rbac.NewCatalog(entries("application.deploy", 0))
	ps := rbac.NewPermissionSet()

	// Act
	_, err := cat.Allows(ps, "application.unknown")

	// Assert
	if err == nil {
		t.Fatalf("expected error for unknown permission_key, got nil")
	}
}

func TestCatalog_Keys_roundTripsSortedPermissionKeys(t *testing.T) {
	// Arrange
	cat, _ := rbac.NewCatalog(entries("application.view", 5, "application.deploy", 0))
	ps, _ := cat.ToPermissionSet([]string{"application.view", "application.deploy"})

	// Act
	keys := cat.Keys(ps)

	// Assert
	want := []string{"application.deploy", "application.view"}
	if len(keys) != len(want) {
		t.Fatalf("expected %v, got %v", want, keys)
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("expected %v, got %v", want, keys)
		}
	}
}

func TestCatalog_Keys_onlyIncludesSetBits(t *testing.T) {
	// Arrange
	cat, _ := rbac.NewCatalog(entries("application.view", 0, "application.deploy", 1))
	ps, _ := cat.ToPermissionSet([]string{"application.view"})

	// Act
	keys := cat.Keys(ps)

	// Assert
	if len(keys) != 1 || keys[0] != "application.view" {
		t.Fatalf("expected only [application.view], got %v", keys)
	}
}

func TestCatalog_ServiceOf_returnsTheRegisteringServiceNotTheKeyPrefix(t *testing.T) {
	// Arrange: workloadobs registers keys prefixed "workload.", so the prefix is
	// not the name a Project enables.
	cat, err := rbac.NewCatalog([]rbac.CatalogEntry{
		{Service: "workloadobs", PermissionKey: "workloadobs.logs.read", BitIndex: 0},
		{Service: "storage", PermissionKey: "storage.buckets.read", BitIndex: 1},
	})
	if err != nil {
		t.Fatalf("unexpected error building catalog: %v", err)
	}

	// Act
	got, ok := cat.ServiceOf("workloadobs.logs.read")
	_, unknownOK := cat.ServiceOf("no.such.key")

	// Assert
	if !ok || got != "workloadobs" {
		t.Fatalf("ServiceOf = %q, %v; want workloadobs, true", got, ok)
	}
	if unknownOK {
		t.Fatal("ServiceOf reported an unknown key as known")
	}
}
