package project_test

import (
	"slices"
	"testing"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/project"
)

func TestReadPermissionKeys_AreDisjointFromWritePermissionKeys(t *testing.T) {
	// Arrange
	seen := make(map[string]bool, len(project.ReadPermissionKeys))
	for _, key := range project.ReadPermissionKeys {
		seen[key] = true
	}

	// Act & Assert
	for _, key := range project.WritePermissionKeys {
		if seen[key] {
			t.Fatalf("permission_key %q appears in both ReadPermissionKeys and WritePermissionKeys", key)
		}
	}
}

func TestAllPermissionKeys_IsTheUnionOfReadAndWritePermissionKeys(t *testing.T) {
	// Arrange
	want := len(project.ReadPermissionKeys) + len(project.WritePermissionKeys)

	// Act
	got := len(project.AllPermissionKeys)

	// Assert
	if got != want {
		t.Fatalf("len(AllPermissionKeys) = %d, want %d (len(ReadPermissionKeys) + len(WritePermissionKeys))", got, want)
	}
	for _, key := range append(append([]string{}, project.ReadPermissionKeys...), project.WritePermissionKeys...) {
		found := slices.Contains(project.AllPermissionKeys, key)
		if !found {
			t.Fatalf("AllPermissionKeys is missing %q", key)
		}
	}
}

func TestPredefinedRoleSpecs_EveryPermissionKeyIsARegisteredProjectKey(t *testing.T) {
	// Arrange: a predefined role referencing a permission_key Project
	// Service never registers would fail at RegisterCatalog time
	// (resolvePermissionSet rejects unknown keys) - this guards that gap at
	// the declaration site.
	known := make(map[string]bool, len(project.AllPermissionKeys))
	for _, key := range project.AllPermissionKeys {
		known[key] = true
	}

	// Act & Assert
	for _, role := range project.PredefinedRoleSpecs {
		if role.Name == "" {
			t.Fatalf("PredefinedRoleSpecs contains a role with an empty Name")
		}
		if len(role.PermissionKeys) == 0 {
			t.Fatalf("predefined role %q has no permission_keys", role.Name)
		}
		for _, key := range role.PermissionKeys {
			if !known[key] {
				t.Fatalf("predefined role %q references unknown permission_key %q", role.Name, key)
			}
		}
	}
}

func TestPermissionSpecs_IncludesNotificationsReceiveKeyAtReaderTier(t *testing.T) {
	// Arrange: notification-service-design.md 4.2節's standard registration
	// path - project.notifications.receive must reach IAM's catalog via the
	// same PermissionSpecs DescribeCatalog already returns, at tier=reader so
	// it lands in every basic role automatically
	// (services/iam/admin/catalog_test.go's
	// TestCatalogService_RegisterPermission_notificationReceiveKeyAtReaderTierReachesBasicRoles).
	// It is deliberately not in ReadPermissionKeys: unlike project.projects.read
	// etc., Project Service's own RPCs never pass it to requirePermission -
	// only notification-worker's fan-out checks it.
	want := rbac.PermissionSpec{Key: project.PermissionProjectNotificationsReceive, Tier: rbac.TierReader}

	// Act & Assert
	for _, spec := range project.PermissionSpecs {
		if spec.Key == want.Key {
			if spec != want {
				t.Fatalf("PermissionSpecs entry for %q = %+v, want %+v", want.Key, spec, want)
			}
			return
		}
	}
	t.Fatalf("PermissionSpecs is missing %q", want.Key)
}

func TestPermissionProjectNotificationsReceive_IsNotAnRPCPermissionKey(t *testing.T) {
	// Arrange: guards the classification above - if a future change starts
	// checking this key via requirePermission, it belongs in
	// ReadPermissionKeys/AllPermissionKeys instead, and this test should be
	// removed along with that change.
	for _, key := range project.AllPermissionKeys {
		if key == project.PermissionProjectNotificationsReceive {
			t.Fatalf("AllPermissionKeys unexpectedly contains %q", project.PermissionProjectNotificationsReceive)
		}
	}
}

func TestReadPermissionKeys_OnlyContainsReadOnlyKeys(t *testing.T) {
	// Arrange: viewer-eligible keys must only ever view state - this test
	// guards against a future PermissionXxxDelete/Create key accidentally
	// being classified as read-only.
	want := []string{project.PermissionProjectRead, project.PermissionEnvironmentRead, project.PermissionServiceRead, project.PermissionTaskRead}

	// Act
	got := project.ReadPermissionKeys

	// Assert
	if len(got) != len(want) {
		t.Fatalf("ReadPermissionKeys = %v, want %v", got, want)
	}
	for i, key := range want {
		if got[i] != key {
			t.Fatalf("ReadPermissionKeys[%d] = %q, want %q", i, got[i], key)
		}
	}
}

func TestPredefinedRoleSpecs_EnvironmentReaderCarriesOnlyEnvironmentRead(t *testing.T) {
	// Arrange: Application Service self-grants this role (ADR-0059 Decision 2)
	// so it can confirm an environment exists; it must not carry any other
	// project permission.
	want := []string{project.PermissionEnvironmentRead}

	// Act
	var got []string
	for _, role := range project.PredefinedRoleSpecs {
		if role.Name == "project.environments.reader" {
			got = role.PermissionKeys
		}
	}

	// Assert
	if len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("project.environments.reader permission_keys = %v, want %v", got, want)
	}
}

func TestPredefinedRoleSpecs_ProjectReaderCarriesOnlyProjectRead(t *testing.T) {
	// Arrange: Routing Service self-grants this role to resolve a Project's
	// workload cluster through GetProject; it must carry nothing else.
	want := []string{project.PermissionProjectRead}

	// Act
	var got []string
	for _, role := range project.PredefinedRoleSpecs {
		if role.Name == "project.projects.reader" {
			got = role.PermissionKeys
		}
	}

	// Assert
	if len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("project.projects.reader permission_keys = %v, want %v", got, want)
	}
}

func TestWritePermissionKeys_IncludeTheUpdateKeysAtWriterTier(t *testing.T) {
	// Arrange: UpdateProject / UpdateEnvironment mutate state, so their keys are
	// writer-tier and must reach IAM's catalog through PermissionSpecs.
	for _, key := range []string{project.PermissionProjectUpdate, project.PermissionEnvironmentUpdate} {
		// Act
		inWrite := slices.Contains(project.WritePermissionKeys, key)
		var spec *rbac.PermissionSpec
		for i := range project.PermissionSpecs {
			if project.PermissionSpecs[i].Key == key {
				spec = &project.PermissionSpecs[i]
			}
		}

		// Assert
		if !inWrite {
			t.Errorf("WritePermissionKeys is missing %q", key)
		}
		if spec == nil || spec.Tier != rbac.TierWriter {
			t.Errorf("PermissionSpecs entry for %q = %+v, want tier writer", key, spec)
		}
	}
	if project.PermissionProjectUpdate != "project.projects.update" || project.PermissionEnvironmentUpdate != "project.environments.update" {
		t.Errorf("keys = %q, %q; want project.projects.update, project.environments.update", project.PermissionProjectUpdate, project.PermissionEnvironmentUpdate)
	}
}
