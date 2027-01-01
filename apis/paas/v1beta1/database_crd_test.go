package v1beta1_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func newDatabase(mutate func(*paasv1beta1.DatabaseSpec)) *paasv1beta1.Database {
	db := &paasv1beta1.Database{
		Name: "db-abcdefghij", Namespace: "default",
		Spec: paasv1beta1.DatabaseSpec{
			Name:               "orders-db",
			DisplayName:        "orders-db",
			Version:            "17",
			Plan:               paasv1beta1.DatabasePlanSmall,
			StorageGB:          20,
			DeletionProtection: true,
		},
	}
	if mutate != nil {
		mutate(&db.Spec)
	}
	return db
}

func TestDatabaseCRD_appliesTheDocumentedDefaults(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	db := newDatabase(func(s *paasv1beta1.DatabaseSpec) { s.Engine = "" })

	// Act
	require.NoError(t, c.Create(context.Background(), db))

	// Assert
	var got paasv1beta1.Database
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(db), &got))
	require.Equal(t, paasv1beta1.DatabaseEnginePostgres, got.Spec.Engine)
	require.False(t, got.Spec.HighAvailability)
	require.False(t, got.Spec.Suspended)
}

func TestDatabaseCRD_deletionProtectionDefaultsToTrueWhenOmitted(t *testing.T) {
	// Arrange: a client that never sends the field (not the Go client)
	c := startCRDEnvtest(t)
	raw := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": paasv1beta1.GroupVersion.String(),
		"kind":       "Database",
		"metadata":   map[string]any{"name": "db-rawrawraw1", "namespace": "default"},
		"spec": map[string]any{
			"name": "orders-db", "displayName": "orders-db", "version": "17", "plan": "db.small", "storageGB": int64(20),
		},
	}}

	// Act
	require.NoError(t, c.Create(context.Background(), raw))

	// Assert
	var got paasv1beta1.Database
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(raw), &got))
	require.True(t, got.Spec.DeletionProtection)
}

func TestDatabaseCRD_deletionProtectionFalseIsKept(t *testing.T) {
	c := startCRDEnvtest(t)
	db := newDatabase(func(s *paasv1beta1.DatabaseSpec) { s.DeletionProtection = false })

	require.NoError(t, c.Create(context.Background(), db))

	var got paasv1beta1.Database
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(db), &got))
	require.False(t, got.Spec.DeletionProtection)
}

func TestDatabaseCRD_rejectsValuesOutsideTheAllowedSets(t *testing.T) {
	cases := map[string]func(*paasv1beta1.DatabaseSpec){
		"unknown engine":        func(s *paasv1beta1.DatabaseSpec) { s.Engine = "MYSQL" },
		"unsupported version":   func(s *paasv1beta1.DatabaseSpec) { s.Version = "12" },
		"unknown plan":          func(s *paasv1beta1.DatabaseSpec) { s.Plan = "db.huge" },
		"unknown extension":     func(s *paasv1beta1.DatabaseSpec) { s.Extensions = []paasv1beta1.DatabaseExtension{"plpython3u"} },
		"zero storage":          func(s *paasv1beta1.DatabaseSpec) { s.StorageGB = 0 },
		"empty display name":    func(s *paasv1beta1.DatabaseSpec) { s.DisplayName = "" },
		"display name over 128": func(s *paasv1beta1.DatabaseSpec) { s.DisplayName = strings.Repeat("a", 129) },
		"nano above its cap":    func(s *paasv1beta1.DatabaseSpec) { s.Plan, s.StorageGB = paasv1beta1.DatabasePlanNano, 11 },
		"small above its cap":   func(s *paasv1beta1.DatabaseSpec) { s.Plan, s.StorageGB = paasv1beta1.DatabasePlanSmall, 101 },
		"medium above its cap":  func(s *paasv1beta1.DatabaseSpec) { s.Plan, s.StorageGB = paasv1beta1.DatabasePlanMedium, 501 },
	}
	c := startCRDEnvtest(t)
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			require.Error(t, c.Create(context.Background(), newDatabase(mutate)))
		})
	}
}

func TestDatabaseCRD_acceptsTheStorageCapOfEachPlan(t *testing.T) {
	caps := map[paasv1beta1.DatabasePlan]int32{
		paasv1beta1.DatabasePlanNano:   10,
		paasv1beta1.DatabasePlanSmall:  100,
		paasv1beta1.DatabasePlanMedium: 500,
	}
	c := startCRDEnvtest(t)
	for plan, limit := range caps {
		t.Run(string(plan), func(t *testing.T) {
			db := newDatabase(func(s *paasv1beta1.DatabaseSpec) { s.Plan, s.StorageGB = plan, limit })
			db.Name = "db-cap-" + strings.ReplaceAll(string(plan), ".", "-")

			require.NoError(t, c.Create(context.Background(), db))
		})
	}
}

func TestDatabaseCRD_nameMustBeADNS1035LabelOfAtMost40Characters(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	cases := map[string]string{
		"empty":                  "",
		"upper case":             "Orders",
		"starts with a digit":    "1orders",
		"ends with a hyphen":     "orders-",
		"longer than 40 letters": strings.Repeat("a", 41),
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			err := c.Create(context.Background(), newDatabase(func(s *paasv1beta1.DatabaseSpec) { s.Name = value }))

			// Assert
			require.Error(t, err)
		})
	}
}

func TestDatabaseCRD_nameIsImmutable(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	db := newDatabase(nil)
	db.Name = "db-name-immut1"
	require.NoError(t, c.Create(context.Background(), db))

	// Act
	db.Spec.Name = "renamed"
	err := c.Update(context.Background(), db)

	// Assert
	require.ErrorContains(t, err, "name is immutable")
}

func TestDatabaseCRD_storageCanGrowButNotShrink(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	db := newDatabase(nil)
	require.NoError(t, c.Create(context.Background(), db))

	// Act / Assert: grow
	db.Spec.StorageGB = 40
	require.NoError(t, c.Update(context.Background(), db))

	// Act / Assert: shrink
	db.Spec.StorageGB = 30
	require.ErrorContains(t, c.Update(context.Background(), db), "storageGB can only grow")
}

func TestDatabaseCRD_versionCanOnlyMoveForward(t *testing.T) {
	// Arrange: CNPG refuses a major downgrade (spike D8); the CRD says so up front
	c := startCRDEnvtest(t)
	db := newDatabase(nil)
	require.NoError(t, c.Create(context.Background(), db))

	// Act / Assert
	db.Spec.Version = "18"
	require.NoError(t, c.Update(context.Background(), db))
	db.Spec.Version = "16"
	require.ErrorContains(t, c.Update(context.Background(), db), "version can only move forward")
}

func TestDatabaseCRD_suspendedPlanAndHAChangesAreAllowed(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	db := newDatabase(nil)
	require.NoError(t, c.Create(context.Background(), db))

	// Act
	db.Spec.Suspended, db.Spec.Plan, db.Spec.HighAvailability = true, paasv1beta1.DatabasePlanMedium, true

	// Assert
	require.NoError(t, c.Update(context.Background(), db))
}

func TestDatabaseCRD_restoreFromIsSetAtCreationAndFrozenAfterwards(t *testing.T) {
	target := metav1.NewTime(time.Date(2026, 10, 17, 3, 0, 0, 0, time.UTC))
	restore := &paasv1beta1.DatabaseRestoreSource{DatabaseID: "db-source0001", TargetTime: &target}

	c := startCRDEnvtest(t)
	create := func(t *testing.T, name string, restore *paasv1beta1.DatabaseRestoreSource) *paasv1beta1.Database {
		t.Helper()
		db := newDatabase(func(s *paasv1beta1.DatabaseSpec) { s.RestoreFrom = restore })
		db.Name = name
		require.NoError(t, c.Create(context.Background(), db))
		return db
	}

	t.Run("kept as written", func(t *testing.T) {
		db := newDatabase(func(s *paasv1beta1.DatabaseSpec) { s.RestoreFrom = restore })
		db.Name = "db-restore-kept"
		require.NoError(t, c.Create(context.Background(), db))

		var got paasv1beta1.Database
		require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(db), &got))
		require.Equal(t, "db-source0001", got.Spec.RestoreFrom.DatabaseID)
		require.True(t, target.Equal(got.Spec.RestoreFrom.TargetTime))
	})
	t.Run("cannot be changed", func(t *testing.T) {
		db := create(t, "db-restore-chg", restore)

		db.Spec.RestoreFrom = &paasv1beta1.DatabaseRestoreSource{DatabaseID: "db-other00001"}

		require.ErrorContains(t, c.Update(context.Background(), db), "restoreFrom is immutable")
	})
	t.Run("cannot be removed", func(t *testing.T) {
		db := create(t, "db-restore-rm", restore)

		db.Spec.RestoreFrom = nil

		require.ErrorContains(t, c.Update(context.Background(), db), "restoreFrom is immutable")
	})
	t.Run("cannot be added later", func(t *testing.T) {
		db := create(t, "db-restore-add", nil)

		db.Spec.RestoreFrom = restore

		require.ErrorContains(t, c.Update(context.Background(), db), "restoreFrom is immutable")
	})
}

func TestDatabaseCRD_statusSubresourceCarriesTheObservedFields(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	db := newDatabase(nil)
	require.NoError(t, c.Create(context.Background(), db))

	// Act
	now := metav1.NewTime(time.Date(2026, 10, 17, 3, 0, 0, 0, time.UTC))
	db.Status = paasv1beta1.DatabaseStatus{
		Phase:                paasv1beta1.DatabasePhaseReady,
		Endpoint:             &paasv1beta1.DatabaseEndpoint{Host: "db-abcdefghij-rw.env-e1.svc", Port: 5432},
		ReadyInstances:       1,
		LastSuccessfulBackup: &now,
	}
	require.NoError(t, c.Status().Update(context.Background(), db))

	// Assert
	var got paasv1beta1.Database
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(db), &got))
	require.Equal(t, paasv1beta1.DatabasePhaseReady, got.Status.Phase)
	require.Equal(t, int32(5432), got.Status.Endpoint.Port)
}

func TestDatabaseCRD_extensionsCanBeAddedButNotRemoved(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	db := newDatabase(nil)
	require.NoError(t, c.Create(context.Background(), db))

	// Act & Assert
	db.Spec.Extensions = []paasv1beta1.DatabaseExtension{paasv1beta1.DatabaseExtensionVector}
	require.NoError(t, c.Update(context.Background(), db))
	db.Spec.Extensions = nil
	require.ErrorContains(t, c.Update(context.Background(), db), "extensions can only be added")
}
