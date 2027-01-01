package database_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/services/database"
)

const defaultStorageClassAnnotation = "storageclass.kubernetes.io/is-default-class"

func storageClass(name string, isDefault, expandable bool) *storagev1.StorageClass {
	sc := &storagev1.StorageClass{
		Name:                 name,
		Provisioner:          "example.test/provisioner",
		AllowVolumeExpansion: new(expandable),
	}
	if isDefault {
		sc.Annotations = map[string]string{defaultStorageClassAnnotation: "true"}
	}
	return sc
}

func update(id string, mutate func(*change)) database.UpdateInput {
	in := change{ProjectID: testProject, EnvironmentID: testEnvID, DatabaseID: id}
	mutate(&in)
	return in.toInput()
}

func TestUpdateDatabase_ChangesOnlyTheFieldsGiven(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))
	svc := newService(t, c)

	// Act
	_, err := updateDatabase(t, svc, context.Background(), update(dbID(1), func(in *change) {
		in.Plan = new(paasv1beta1.DatabasePlanMedium)
		in.HighAvailability = new(true)
		in.DeletionProtection = new(false)
		in.DisplayName = new("orders-primary")
	}))

	// Assert
	require.NoError(t, err)
	spec := getDatabase(t, c, dbID(1)).Spec
	require.Equal(t, paasv1beta1.DatabasePlanMedium, spec.Plan)
	require.True(t, spec.HighAvailability)
	require.False(t, spec.DeletionProtection)
	require.Equal(t, "orders-primary", spec.DisplayName)
	require.EqualValues(t, 20, spec.StorageGB, "untouched")
	require.Equal(t, "17", spec.Version, "untouched")
}

func TestUpdateDatabase_RejectsInvalidChanges(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*change)
	}{
		{"empty display name", func(in *change) { in.DisplayName = new("") }},
		{"display name over 128 characters", func(in *change) { in.DisplayName = new(strings.Repeat("x", 129)) }},
		{"unknown plan", func(in *change) { in.Plan = new(paasv1beta1.DatabasePlan("db.gigantic")) }},
		{"unsupported version", func(in *change) { in.Version = new("15") }},
		{"storage shrink", func(in *change) { in.StorageGB = new(int32(10)) }},
		{"storage over the plan cap", func(in *change) { in.StorageGB = new(int32(101)) }},
		{"plan downgrade below the stored size", func(in *change) { in.Plan = new(paasv1beta1.DatabasePlanNano) }},
		{"version going backwards", func(in *change) { in.Version = new("16") }},
		{"malformed database id", func(in *change) { in.DatabaseID = "nope" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))
			before := getDatabase(t, c, dbID(1)).Spec

			// Act
			_, err := updateDatabase(t, newService(t, c), context.Background(), update(dbID(1), tc.mutate))

			// Assert
			require.ErrorIs(t, err, database.ErrInvalidArgument)
			require.Equal(t, before, getDatabase(t, c, dbID(1)).Spec)
		})
	}
}

func TestUpdateDatabase_AllowsAPlanDowngradeWhenTheStorageStillFits(t *testing.T) {
	// Arrange: 8 GB fits db.nano (cap 10).
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) { d.Spec.StorageGB = 8 }))

	// Act
	_, err := updateDatabase(t, newService(t, c), context.Background(), update(dbID(1), func(in *change) {
		in.Plan = new(paasv1beta1.DatabasePlanNano)
	}))

	// Assert
	require.NoError(t, err)
	require.Equal(t, paasv1beta1.DatabasePlanNano, getDatabase(t, c, dbID(1)).Spec.Plan)
}

func TestUpdateDatabase_ChecksTheNewPlanCapAgainstTheNewStorageWhenBothChange(t *testing.T) {
	// Arrange: 20 GB on db.small, whose cap is 100 GB.
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"), storageClass("standard", true, true))

	// Act: 300 GB only fits db.medium, so the request is valid only because both change together.
	_, err := updateDatabase(t, newService(t, c), context.Background(), update(dbID(1), func(in *change) {
		in.Plan = new(paasv1beta1.DatabasePlanMedium)
		in.StorageGB = new(int32(300))
	}))

	// Assert
	require.NoError(t, err)
	spec := getDatabase(t, c, dbID(1)).Spec
	require.Equal(t, paasv1beta1.DatabasePlanMedium, spec.Plan)
	require.EqualValues(t, 300, spec.StorageGB)
}

func TestUpdateDatabase_GrowsStorageOnlyWhereTheStorageClassCanExpand(t *testing.T) {
	cases := []struct {
		name    string
		objs    []client.Object
		opts    []database.Option
		wantErr error
	}{
		{"default class allows expansion", []client.Object{storageClass("standard", true, true)}, nil, nil},
		{"default class forbids expansion", []client.Object{storageClass("local-path", true, false)}, nil, database.ErrStorageNotExpandable},
		{"no default class at all", []client.Object{storageClass("standard", false, true)}, nil, database.ErrStorageNotExpandable},
		{"no class at all", nil, nil, database.ErrStorageNotExpandable},
		{
			"a configured class wins over the default",
			[]client.Object{storageClass("local-path", true, false), storageClass("fast", false, true)},
			[]database.Option{database.WithStorageClass("fast")}, nil,
		},
		{
			"a configured class that forbids expansion",
			[]client.Object{storageClass("standard", true, true), storageClass("fixed", false, false)},
			[]database.Option{database.WithStorageClass("fixed")}, database.ErrStorageNotExpandable,
		},
		{"a configured class that does not exist", nil, []database.Option{database.WithStorageClass("gone")}, database.ErrStorageNotExpandable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			c := newClient(t, append([]client.Object{readyEnvironment(testProject), existingDatabase(1, "orders-db")}, tc.objs...)...)

			// Act
			_, err := updateDatabase(t, newService(t, c, tc.opts...), context.Background(), update(dbID(1), func(in *change) {
				in.StorageGB = new(int32(50))
			}))

			// Assert
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				require.EqualValues(t, 20, getDatabase(t, c, dbID(1)).Spec.StorageGB)
				return
			}
			require.NoError(t, err)
			require.EqualValues(t, 50, getDatabase(t, c, dbID(1)).Spec.StorageGB)
		})
	}
}

func TestUpdateDatabase_DoesNotLookAtTheStorageClassWhenStorageIsUnchanged(t *testing.T) {
	// Arrange: a cluster with a non-expandable class still accepts every other change, and a
	// request that restates the current size is not a growth.
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"), storageClass("local-path", true, false))

	// Act
	_, err := updateDatabase(t, newService(t, c), context.Background(), update(dbID(1), func(in *change) {
		in.StorageGB = new(int32(20))
		in.HighAvailability = new(true)
	}))

	// Assert
	require.NoError(t, err)
}

func TestUpdateDatabase_MajorUpgradeNeedsARecentSuccessfulBackup(t *testing.T) {
	backedUp := func(d *paasv1beta1.Database) {
		d.Status.LastSuccessfulBackup = &metav1.Time{Time: time.Now().Add(-time.Hour)}
	}
	cases := []struct {
		name     string
		existing *paasv1beta1.Database
		wantErr  error
	}{
		{"never backed up", existingDatabase(1, "orders-db"), database.ErrBackupRequired},
		{"has a successful backup", existingDatabase(1, "orders-db", backedUp), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject), tc.existing)

			// Act
			_, err := updateDatabase(t, newService(t, c), context.Background(), update(dbID(1), func(in *change) {
				in.Version = new("18")
			}))

			// Assert
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				require.Equal(t, "17", getDatabase(t, c, dbID(1)).Spec.Version)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "18", getDatabase(t, c, dbID(1)).Spec.Version)
		})
	}
}

func TestUpdateDatabase_RestatingTheCurrentVersionNeedsNoBackup(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))

	// Act
	_, err := updateDatabase(t, newService(t, c), context.Background(), update(dbID(1), func(in *change) {
		in.Version = new("17")
	}))

	// Assert
	require.NoError(t, err)
}

func TestUpdateDatabase_AllowsDuplicateDisplayNames(t *testing.T) {
	// Arrange: the name is the identity, so a display name may repeat.
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"), existingDatabase(2, "billing-db"))

	// Act
	_, err := updateDatabase(t, newService(t, c), context.Background(), update(dbID(1), func(in *change) { in.DisplayName = new("billing-db") }))

	// Assert
	require.NoError(t, err)
}

func TestUpdateDatabase_RefusesToChangeTheName(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))
	in := update(dbID(1), func(in *change) { in.DisplayName = new("x") })
	in.Resource.Name = "renamed"
	in.UpdateMask.Paths = append(in.UpdateMask.Paths, "name")

	// Act
	_, err := updateDatabase(t, newService(t, c), context.Background(), in)

	// Assert
	require.ErrorIs(t, err, fieldmask.ErrImmutable)
	require.Equal(t, "orders-db", getDatabase(t, c, dbID(1)).Spec.Name)
	require.Equal(t, "orders-db", getDatabase(t, c, dbID(1)).Spec.DisplayName, "nothing is applied when any path is refused")
}

func TestUpdateDatabase_AcceptsTheNameWhenItIsUnchanged(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))
	in := update(dbID(1), func(in *change) { in.DisplayName = new("Orders") })
	in.Resource.Name = "orders-db"
	in.UpdateMask.Paths = append(in.UpdateMask.Paths, "name")

	// Act
	_, err := updateDatabase(t, newService(t, c), context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "Orders", getDatabase(t, c, dbID(1)).Spec.DisplayName)
}

func TestUpdateDatabase_RejectsAMaskNamingAFieldNoCallerMaySet(t *testing.T) {
	cases := map[string][]string{
		"no mask":                 nil,
		"suspended has own RPCs":  {"suspended"},
		"engine is fixed":         {"engine"},
		"status is not writable":  {"status.phase"},
		"an id":                   {"database_id"},
		"an unknown path":         {"nope"},
		"one bad path among good": {"plan", "database_id"},
		"wildcard with others":    {"*", "plan"},
	}
	for name, paths := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))
			before := getDatabase(t, c, dbID(1)).Spec
			in := update(dbID(1), func(in *change) { in.Plan = new(paasv1beta1.DatabasePlanMedium) })
			in.UpdateMask.Paths = paths

			// Act
			_, err := updateDatabase(t, newService(t, c), context.Background(), in)

			// Assert
			require.ErrorIs(t, err, database.ErrInvalidArgument)
			require.Equal(t, before, getDatabase(t, c, dbID(1)).Spec)
		})
	}
}

func TestUpdateDatabase_ChecksTheEtag(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))
	current := etag.FromResourceVersion(getDatabase(t, c, dbID(1)).ResourceVersion)
	svc := newService(t, c)
	set := func(tag string) database.UpdateInput {
		return update(dbID(1), func(in *change) { in.Etag = tag; in.DisplayName = new("Orders") })
	}

	// Act
	_, stale := updateDatabase(t, svc, context.Background(), set("stale"))
	_, fresh := updateDatabase(t, svc, context.Background(), set(current))
	_, omitted := svc.UpdateDatabase(context.Background(), set(""))

	// Assert
	require.ErrorIs(t, stale, etag.ErrMismatch)
	require.NoError(t, fresh)
	require.ErrorIs(t, omitted, etag.ErrRequired)
}

func TestUpdateDatabase_EnforcesThePerProjectLimitsOnGrowth(t *testing.T) {
	limits := database.Limits{MaxDatabases: 5, MaxTotalStorageGB: 60, MaxHighAvailability: 1}
	cases := []struct {
		name    string
		mutate  func(*change)
		wantErr error
	}{
		// 20 (db 1) + 30 (db 2) = 50 today; db 1 may grow by 10 and no more.
		{"growth within the total", func(in *change) { in.StorageGB = new(int32(30)) }, nil},
		{"growth over the total", func(in *change) { in.StorageGB = new(int32(31)) }, database.ErrLimitExceeded},
		{"second HA database", func(in *change) { in.HighAvailability = new(true) }, database.ErrLimitExceeded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject), storageClass("standard", true, true),
				existingDatabase(1, "orders-db"),
				existingDatabase(2, "billing-db", func(d *paasv1beta1.Database) { d.Spec.StorageGB, d.Spec.HighAvailability = 30, true }))

			// Act
			_, err := updateDatabase(t, newService(t, c, database.WithLimits(limits)), context.Background(), update(dbID(1), tc.mutate))

			// Assert
			if tc.wantErr == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tc.wantErr)
		})
	}
}

func TestUpdateDatabase_DoesNotRefuseUnrelatedChangesBecauseTheProjectIsOverALimit(t *testing.T) {
	// Arrange: the Project is already over the storage limit (limits were lowered); turning
	// deletion protection off must still work, or the owner could never clean up.
	limits := database.Limits{MaxDatabases: 5, MaxTotalStorageGB: 10, MaxHighAvailability: 1}
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))

	// Act
	_, err := updateDatabase(t, newService(t, c, database.WithLimits(limits)), context.Background(), update(dbID(1), func(in *change) {
		in.DeletionProtection = new(false)
	}))

	// Assert
	require.NoError(t, err)
}

func TestUpdateDatabase_RefusesADatabaseThatIsBeingDeleted(t *testing.T) {
	// Arrange
	deleting := existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) {
		now := metav1.Now()
		d.DeletionTimestamp = &now
		d.Finalizers = []string{paasv1beta1.DatabaseFinalizer}
	})
	c := newClient(t, readyEnvironment(testProject), deleting)

	// Act
	_, err := updateDatabase(t, newService(t, c), context.Background(), update(dbID(1), func(in *change) {
		in.DeletionProtection = new(false)
	}))

	// Assert
	require.ErrorIs(t, err, database.ErrDatabaseDeleting)
}

func TestUpdateDatabase_ReportsAMissingDatabaseAndAnotherProjectsEnvironmentAsNotFound(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment("proj-other"), existingDatabase(1, "orders-db"))
	svc := newService(t, c)

	// Act
	_, missing := updateDatabase(t, svc, context.Background(), update(dbID(9), func(in *change) { in.DeletionProtection = new(false) }))
	_, foreign := updateDatabase(t, svc, context.Background(), update(dbID(1), func(in *change) { in.DeletionProtection = new(false) }))

	// Assert
	require.ErrorIs(t, missing, database.ErrDatabaseNotFound)
	require.ErrorIs(t, foreign, database.ErrDatabaseNotFound, "an Environment of another project looks exactly like a missing Database")
}

func TestUpdateDatabase_RetriesAConflictCausedByTheOrchestratorAndKeepsTheQuotaBalanced(t *testing.T) {
	// Arrange: the first write loses a race with the Orchestrator's status write
	conflicts := 1
	racing := interceptor.Funcs{Update: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
		if _, ok := obj.(*paasv1beta1.Database); ok && conflicts > 0 {
			conflicts--
			return apierrors.NewConflict(paasv1beta1.GroupVersion.WithResource("databases").GroupResource(), obj.GetName(), nil)
		}
		return cl.Update(ctx, obj, opts...)
	}}
	c := newClientWith(t, racing, readyEnvironment(testProject), existingDatabase(1, "orders-db"))
	quota := &fakeQuota{}

	// Act
	_, err := updateDatabase(t, newService(t, c, database.WithQuota(quota)), context.Background(), update(dbID(1), func(in *change) {
		in.HighAvailability = new(true)
	}))

	// Assert: db.small (4) to db.small with HA (12) is +8 once, whatever the retries reserved and gave back
	require.NoError(t, err)
	require.True(t, getDatabase(t, c, dbID(1)).Spec.HighAvailability)
	net := 0
	for _, delta := range quota.deltas {
		net += delta
	}
	require.Equal(t, 8, net, "deltas: %v", quota.deltas)
}

func TestUpdateDatabase_MapsAConflictingWriteToErrConflict(t *testing.T) {
	// Arrange
	conflicting := interceptor.Funcs{Update: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
		if _, ok := obj.(*paasv1beta1.Database); ok {
			return apierrors.NewConflict(paasv1beta1.GroupVersion.WithResource("databases").GroupResource(), obj.GetName(), nil)
		}
		return cl.Update(ctx, obj, opts...)
	}}
	c := newClientWith(t, conflicting, readyEnvironment(testProject), existingDatabase(1, "orders-db"))

	// Act
	_, err := updateDatabase(t, newService(t, c), context.Background(), update(dbID(1), func(in *change) {
		in.DeletionProtection = new(false)
	}))

	// Assert
	require.ErrorIs(t, err, database.ErrConflict)
}

func TestUpdateDatabase_ReportsAnEnvironmentOwnedByAnotherProjectAsNotFound(t *testing.T) {
	// Arrange: the Environment CRD names testProject; the caller authorised itself on another one.
	svc := newService(t, newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db")))

	// Act
	_, err := updateDatabase(t, svc, context.Background(), change{
		ProjectID: "proj-nobody", EnvironmentID: testEnvID, DatabaseID: dbID(1), DeletionProtection: new(false),
	}.toInput())

	// Assert
	require.ErrorIs(t, err, database.ErrDatabaseNotFound)
}
