package audit

import (
	"testing"

	"github.com/lon9/minerva/pkg/rbac"
)

func TestPermissionSpecsDeclareEachKeyAtItsTier(t *testing.T) {
	// Arrange: the tier (not a per-role list) decides which basic roles carry a
	// key (ADR-0029), so a wrong tier silently over- or under-grants access.
	want := map[string]rbac.Tier{
		PermissionAuditRead:             rbac.TierReader,
		PermissionRetentionPolicyRead:   rbac.TierWriter,
		PermissionRetentionPolicyUpdate: rbac.TierWriter,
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

func TestPermissionSpecsHaveNoDuplicateKeys(t *testing.T) {
	// Arrange
	seen := make(map[string]bool, len(PermissionSpecs))

	// Act & Assert
	for _, spec := range PermissionSpecs {
		if seen[spec.Key] {
			t.Fatalf("permission_key %q is declared twice", spec.Key)
		}
		seen[spec.Key] = true
	}
}

func TestPermissionSpecsDefineNoWriteOrArchiveKey(t *testing.T) {
	// Arrange: recording is authenticated by service-to-service identity
	// (3.1節) and archive writes are authorized by the storage service's own
	// role (ADR-0051), so neither may ever be a catalog permission here.
	forbidden := []string{"audit.write", "audit.record", "audit.archive", "audit.archive.write"}

	// Act & Assert
	for _, spec := range PermissionSpecs {
		for _, key := range forbidden {
			if spec.Key == key {
				t.Fatalf("PermissionSpecs declares %q, which must not exist", key)
			}
		}
	}
}

func TestPredefinedRoleSpecsIsEmpty(t *testing.T) {
	// Arrange: the archive-writer role belongs to the storage service (ADR-0051)
	// and audit's keys are fully served by the reader/writer basic tiers.

	// Act
	got := PredefinedRoleSpecs

	// Assert
	if len(got) != 0 {
		t.Fatalf("PredefinedRoleSpecs = %v, want none", got)
	}
}
