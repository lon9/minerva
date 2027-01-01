package registry

import (
	"reflect"
	"sort"
	"testing"

	"github.com/lon9/minerva/pkg/rbac"
)

func TestPermissionSpecsDeclareEachKeyAtItsTier(t *testing.T) {
	// Arrange: the tier decides which basic roles carry a key (ADR-0029), so a
	// wrong tier silently over- or under-grants access to images.
	want := map[string]rbac.Tier{
		"registry.repositories.read":   rbac.TierReader,
		"registry.repositories.write":  rbac.TierWriter,
		"registry.repositories.delete": rbac.TierWriter,
	}

	// Act
	got := make(map[string]rbac.Tier, len(PermissionSpecs))
	for _, spec := range PermissionSpecs {
		got[spec.Key] = spec.Tier
	}

	// Assert
	if len(PermissionSpecs) != len(want) {
		t.Fatalf("PermissionSpecs = %v, want exactly %d specs", PermissionSpecs, len(want))
	}
	for key, tier := range want {
		if gotTier, ok := got[key]; !ok || gotTier != tier {
			t.Errorf("PermissionSpecs[%q] = (%v, present=%v), want tier %v", key, gotTier, ok, tier)
		}
	}
}

func TestAllPermissionKeysMatchesPermissionSpecs(t *testing.T) {
	// Arrange
	fromSpecs := make([]string, len(PermissionSpecs))
	for i, spec := range PermissionSpecs {
		fromSpecs[i] = spec.Key
	}
	sort.Strings(fromSpecs)

	// Act
	got := append([]string{}, AllPermissionKeys...)
	sort.Strings(got)

	// Assert
	if !reflect.DeepEqual(got, fromSpecs) {
		t.Fatalf("AllPermissionKeys = %v, want %v", got, fromSpecs)
	}
}

func TestPredefinedRoleSpecsSplitPushAndDeleteIntoSeparateRoles(t *testing.T) {
	// Arrange: the publisher role is the push credential's permission source for
	// Build and is offered to tenants as pull+push, so it must not carry delete
	// (design 4章). Build's tag cleanup gets its own delete-only role.
	want := []rbac.PredefinedRoleSpec{
		{Name: "registry.repositories.publisher", PermissionKeys: []string{"registry.repositories.read", "registry.repositories.write"}},
		{Name: "registry.repositories.tagCleaner", PermissionKeys: []string{"registry.repositories.delete"}},
		{Name: "registry.repositories.puller", PermissionKeys: []string{"registry.repositories.read"}},
	}

	// Act
	got := PredefinedRoleSpecs

	// Assert
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("PredefinedRoleSpecs = %v, want %v", got, want)
	}
}
