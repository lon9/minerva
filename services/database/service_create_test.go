package database_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	coordinationv1 "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/services/database"
)

func validCreate() database.CreateInput {
	return database.CreateInput{
		ProjectID: testProject, EnvironmentID: testEnvID, Name: "orders-db", DisplayName: "Orders",
		Plan: paasv1beta1.DatabasePlanSmall, StorageGB: 20,
	}
}

func TestCreateDatabase_WritesADatabaseInTheEnvironmentNamespaceWithSafeDefaults(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	svc := newService(t, c)

	// Act
	db, err := svc.CreateDatabase(context.Background(), validCreate())

	// Assert
	require.NoError(t, err)
	require.Equal(t, dbID(1), db.Name)
	stored := getDatabase(t, c, dbID(1))
	require.Equal(t, testNS, stored.Namespace)
	require.Equal(t, map[string]string{
		paasv1beta1.LabelProjectID:     testProject,
		paasv1beta1.LabelEnvironmentID: testEnvID,
		paasv1beta1.LabelDatabaseID:    dbID(1),
		paasv1beta1.LabelName:          "orders-db",
	}, stored.Labels)
	require.Equal(t, paasv1beta1.DatabaseSpec{
		Name: "orders-db", DisplayName: "Orders", Engine: paasv1beta1.DatabaseEnginePostgres, Version: database.DefaultVersion,
		Plan: paasv1beta1.DatabasePlanSmall, StorageGB: 20, DeletionProtection: true,
	}, stored.Spec, "the Database starts deletion-protected, on the default version, not suspended")
}

func TestCreateDatabase_KeepsAnExplicitlyDisabledDeletionProtectionAndTheRequestedShape(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	in := validCreate()
	in.Version = "16"
	in.Plan = paasv1beta1.DatabasePlanMedium
	in.StorageGB = 400
	in.HighAvailability = true
	in.DeletionProtection = new(false)

	// Act
	_, err := newService(t, c).CreateDatabase(context.Background(), in)

	// Assert
	require.NoError(t, err)
	spec := getDatabase(t, c, dbID(1)).Spec
	require.Equal(t, "16", spec.Version)
	require.Equal(t, paasv1beta1.DatabasePlanMedium, spec.Plan)
	require.EqualValues(t, 400, spec.StorageGB)
	require.True(t, spec.HighAvailability)
	require.False(t, spec.DeletionProtection, "a false must be stored, not replaced by the default")
}

func TestCreateDatabase_RejectsInvalidInputBeforeWritingOrReservingAnything(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*database.CreateInput)
	}{
		{"empty project", func(in *database.CreateInput) { in.ProjectID = "" }},
		{"malformed environment id", func(in *database.CreateInput) { in.EnvironmentID = "Not_A_Label" }},
		{"empty name", func(in *database.CreateInput) { in.Name = "" }},
		{"name with an upper-case letter", func(in *database.CreateInput) { in.Name = "Orders" }},
		{"name starting with a digit", func(in *database.CreateInput) { in.Name = "1orders" }},
		{"name over 40 characters", func(in *database.CreateInput) { in.Name = strings.Repeat("a", 41) }},
		{"display name over 128 characters", func(in *database.CreateInput) { in.DisplayName = strings.Repeat("あ", 129) }},
		{"display name with a control character", func(in *database.CreateInput) { in.DisplayName = "bad\nname" }},
		{"unsupported version", func(in *database.CreateInput) { in.Version = "15" }},
		{"non-numeric version", func(in *database.CreateInput) { in.Version = "latest" }},
		{"unspecified plan", func(in *database.CreateInput) { in.Plan = "" }},
		{"unknown plan", func(in *database.CreateInput) { in.Plan = "db.gigantic" }},
		{"zero storage", func(in *database.CreateInput) { in.StorageGB = 0 }},
		{"negative storage", func(in *database.CreateInput) { in.StorageGB = -5 }},
		{"storage over the nano cap", func(in *database.CreateInput) { in.Plan, in.StorageGB = paasv1beta1.DatabasePlanNano, 11 }},
		{"storage over the small cap", func(in *database.CreateInput) { in.StorageGB = 101 }},
		{"storage over the medium cap", func(in *database.CreateInput) { in.Plan, in.StorageGB = paasv1beta1.DatabasePlanMedium, 501 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject))
			quota := &fakeQuota{}
			in := validCreate()
			tc.mutate(&in)

			// Act
			_, err := newService(t, c, database.WithQuota(quota)).CreateDatabase(context.Background(), in)

			// Assert
			require.ErrorIs(t, err, database.ErrInvalidArgument)
			require.Empty(t, listDatabases(t, c))
			require.Empty(t, quota.deltas, "nothing is reserved for a request that cannot succeed")
		})
	}
}

func TestCreateDatabase_ReportsAnEnvironmentOfAnotherProjectAsNotFound(t *testing.T) {
	// Arrange: the Environment id exists but belongs to someone else.
	svc := newService(t, newClient(t, readyEnvironment("proj-other")))
	in := validCreate()
	in.ProjectID = "proj-other"

	// Act
	_, err := svc.CreateDatabase(context.Background(), in)

	// Assert
	require.ErrorIs(t, err, envensure.ErrEnvironmentNotFound)
}

func TestCreateDatabase_IsRetryableWhileTheNamespaceIsNotReady(t *testing.T) {
	// Arrange: no Environment CRD yet, so Ensure creates it and the Orchestrator has not made the Namespace.
	c := newClient(t)
	quota := &fakeQuota{}

	// Act
	_, err := newService(t, c, database.WithQuota(quota)).CreateDatabase(context.Background(), validCreate())

	// Assert
	var notReady *envensure.NamespaceNotReadyError
	require.ErrorAs(t, err, &notReady)
	require.Empty(t, listDatabases(t, c))
	require.Empty(t, quota.deltas)
}

func TestCreateDatabase_RejectsANameAlreadyUsedInTheEnvironment(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(7, "orders-db"))
	quota := &fakeQuota{}

	// Act
	_, err := newService(t, c, database.WithQuota(quota)).CreateDatabase(context.Background(), validCreate())

	// Assert
	require.ErrorIs(t, err, database.ErrDuplicateName)
	require.Len(t, listDatabases(t, c), 1)
	require.Empty(t, quota.deltas)
}

func TestCreateDatabase_AllowsTheSameNameInAnotherEnvironment(t *testing.T) {
	// Arrange: "orders-db" exists in env-other; this Environment has none.
	other := existingDatabase(7, "orders-db", func(d *paasv1beta1.Database) { d.Namespace = "env-env-other" })
	c := newClient(t, readyEnvironment(testProject), other)

	// Act
	_, err := newService(t, c).CreateDatabase(context.Background(), validCreate())

	// Assert
	require.NoError(t, err)
}

func TestCreateDatabase_UsesTheNameAsTheDisplayNameWhenNoneIsGiven(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	in := validCreate()
	in.DisplayName = "  "

	// Act
	_, err := newService(t, c).CreateDatabase(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "orders-db", getDatabase(t, c, dbID(1)).Spec.DisplayName)
}

func TestCreateDatabase_AllowsTwoDatabasesToShareADisplayName(t *testing.T) {
	// Arrange: the name is the identity; the display name is only a label for people.
	c := newClient(t, readyEnvironment(testProject), existingDatabase(7, "billing-db", func(d *paasv1beta1.Database) { d.Spec.DisplayName = "Orders" }))

	// Act
	_, err := newService(t, c).CreateDatabase(context.Background(), validCreate())

	// Assert
	require.NoError(t, err)
}

func TestCreateDatabase_ReservesTheQuotaUnitsOfThePlan(t *testing.T) {
	// Arrange
	quota := &fakeQuota{}
	svc := newService(t, newClient(t, readyEnvironment(testProject)), database.WithQuota(quota))

	// Act
	_, err := svc.CreateDatabase(context.Background(), validCreate())

	// Assert
	require.NoError(t, err)
	require.Equal(t, []int{4}, quota.deltas)
}

func TestCreateDatabase_WritesNothingWhenTheClusterHasNoCapacity(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	quota := &fakeQuota{reserveErr: database.ErrQuotaExceeded}

	// Act
	_, err := newService(t, c, database.WithQuota(quota)).CreateDatabase(context.Background(), validCreate())

	// Assert
	require.ErrorIs(t, err, database.ErrQuotaExceeded)
	require.Empty(t, listDatabases(t, c))
}

func TestCreateDatabase_ReturnsTheQuotaUnitsWhenTheWriteFails(t *testing.T) {
	// Arrange
	failCreate := interceptor.Funcs{Create: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
		if _, ok := obj.(*paasv1beta1.Database); ok {
			return errors.New("etcd unavailable")
		}
		return cl.Create(ctx, obj, opts...)
	}}
	c := newClientWith(t, failCreate, readyEnvironment(testProject))
	quota := &fakeQuota{}

	// Act
	_, err := newService(t, c, database.WithQuota(quota)).CreateDatabase(context.Background(), validCreate())

	// Assert
	require.Error(t, err)
	require.Equal(t, []int{4, -4}, quota.deltas, "the units reserved for a Database that never existed is handed back")
}

func TestCreateDatabase_EnforcesThePerProjectLimits(t *testing.T) {
	limits := database.Limits{MaxDatabases: 2, MaxTotalStorageGB: 50, MaxHighAvailability: 1}
	otherEnv := func(n int, name string, mutate ...func(*paasv1beta1.Database)) *paasv1beta1.Database {
		return existingDatabase(n, name, append([]func(*paasv1beta1.Database){func(d *paasv1beta1.Database) { d.Namespace = "env-env-two" }}, mutate...)...)
	}
	cases := []struct {
		name     string
		existing []client.Object
		mutate   func(*database.CreateInput)
		wantErr  error
	}{
		{"fits", []client.Object{existingDatabase(7, "a")}, nil, nil},
		{"one database too many", []client.Object{existingDatabase(7, "a"), existingDatabase(8, "b")}, nil, database.ErrLimitExceeded},
		{"databases in another environment of the project count", []client.Object{existingDatabase(7, "a"), otherEnv(8, "b")}, nil, database.ErrLimitExceeded},
		{
			"databases of another project do not count",
			[]client.Object{
				existingDatabase(7, "a", func(d *paasv1beta1.Database) { d.Labels[paasv1beta1.LabelProjectID] = "proj-other" }),
				existingDatabase(8, "b", func(d *paasv1beta1.Database) { d.Labels[paasv1beta1.LabelProjectID] = "proj-other" }),
			},
			nil, nil,
		},
		{"total storage over the limit", []client.Object{existingDatabase(7, "a", func(d *paasv1beta1.Database) { d.Spec.StorageGB = 40 })}, nil, database.ErrLimitExceeded},
		{"total storage exactly at the limit", []client.Object{existingDatabase(7, "a", func(d *paasv1beta1.Database) { d.Spec.StorageGB = 30 })}, nil, nil},
		{
			"second HA database over the limit",
			[]client.Object{existingDatabase(7, "a", func(d *paasv1beta1.Database) { d.Spec.HighAvailability, d.Spec.StorageGB = true, 5 })},
			func(in *database.CreateInput) { in.HighAvailability = true }, database.ErrLimitExceeded,
		},
		{
			"a non-HA database is not held back by HA ones",
			[]client.Object{existingDatabase(7, "a", func(d *paasv1beta1.Database) { d.Spec.HighAvailability, d.Spec.StorageGB = true, 5 })},
			nil, nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			c := newClient(t, append([]client.Object{readyEnvironment(testProject)}, tc.existing...)...)
			quota := &fakeQuota{}
			in := validCreate()
			if tc.mutate != nil {
				tc.mutate(&in)
			}

			// Act
			_, err := newService(t, c, database.WithLimits(limits), database.WithQuota(quota)).CreateDatabase(context.Background(), in)
			if tc.name == "total storage over the limit" {
				require.ErrorContains(t, err, "40 GB in use")
			}

			// Assert
			if tc.wantErr == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tc.wantErr)
			require.Len(t, listDatabases(t, c), len(tc.existing), "a refused Database is not written")
			require.Empty(t, quota.deltas, "the project limit is checked before anything is reserved")
		})
	}
}

func TestCreateDatabase_DefaultLimitsAreGenerousButFinite(t *testing.T) {
	// Arrange / Act / Assert: guards against shipping a zero Limits that would refuse everything or nothing.
	require.Positive(t, database.DefaultLimits.MaxDatabases)
	require.Positive(t, database.DefaultLimits.MaxTotalStorageGB)
	require.Positive(t, database.DefaultLimits.MaxHighAvailability)
	require.GreaterOrEqual(t, database.DefaultLimits.MaxTotalStorageGB, 100, "one db.small at its cap must fit")
}

func nameLease(holder string, createdAt time.Time) *coordinationv1.Lease {
	return &coordinationv1.Lease{
		Name: "name-database-orders-db", Namespace: testNS, CreationTimestamp: metav1.NewTime(createdAt),
		Spec: coordinationv1.LeaseSpec{HolderIdentity: &holder},
	}
}

func listLeases(t *testing.T, c client.Client) []coordinationv1.Lease {
	t.Helper()
	var list coordinationv1.LeaseList
	require.NoError(t, c.List(context.Background(), &list))
	return list.Items
}

func TestCreateDatabase_ReservesTheNameWithALeaseOwnedByTheDatabase(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))

	// Act
	db, err := newService(t, c).CreateDatabase(context.Background(), validCreate())

	// Assert
	require.NoError(t, err)
	leases := listLeases(t, c)
	require.Len(t, leases, 1)
	require.Equal(t, "name-database-orders-db", leases[0].Name)
	require.Equal(t, db.Name, *leases[0].Spec.HolderIdentity)
	require.Len(t, leases[0].OwnerReferences, 1)
	require.Equal(t, db.Name, leases[0].OwnerReferences[0].Name)
}

func TestCreateDatabase_RejectsANameReservedByACreateStillInFlightWithoutTouchingTheQuota(t *testing.T) {
	// Arrange: another request reserved the name a moment ago and has not created its Database yet.
	c := newClient(t, readyEnvironment(testProject), nameLease("db-other", time.Now()))
	quota := &fakeQuota{}

	// Act
	_, err := newService(t, c, database.WithQuota(quota)).CreateDatabase(context.Background(), validCreate())

	// Assert
	require.ErrorIs(t, err, database.ErrDuplicateName)
	require.Empty(t, listDatabases(t, c))
	require.Empty(t, quota.deltas, "the name is settled before any unit is reserved")
}

func TestCreateDatabase_TakesOverAReservationItsCreatorAbandoned(t *testing.T) {
	// Arrange: a creator died long ago between reserving the name and creating the Database.
	c := newClient(t, readyEnvironment(testProject), nameLease("db-other", time.Now().Add(-time.Hour)))

	// Act
	db, err := newService(t, c).CreateDatabase(context.Background(), validCreate())

	// Assert
	require.NoError(t, err)
	leases := listLeases(t, c)
	require.Len(t, leases, 1)
	require.Equal(t, db.Name, *leases[0].Spec.HolderIdentity)
}

func TestCreateDatabase_ReleasesTheNameAndReturnsTheUnitsWhenTheCreateFails(t *testing.T) {
	// Arrange
	c := newClientWith(t, interceptor.Funcs{Create: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
		if _, ok := obj.(*paasv1beta1.Database); ok {
			return apierrors.NewInternalError(errors.New("etcd unavailable"))
		}
		return cl.Create(ctx, obj, opts...)
	}}, readyEnvironment(testProject))
	quota := &fakeQuota{}

	// Act
	_, err := newService(t, c, database.WithQuota(quota)).CreateDatabase(context.Background(), validCreate())

	// Assert
	require.Error(t, err)
	require.Empty(t, listLeases(t, c), "a failed create must not keep the name")
	require.Len(t, quota.deltas, 2)
	require.Equal(t, 0, quota.deltas[0]+quota.deltas[1])
}

func TestCreateDatabase_ReleasesTheNameWhenTheQuotaIsRefused(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	quota := &fakeQuota{reserveErr: database.ErrQuotaExceeded}

	// Act
	_, err := newService(t, c, database.WithQuota(quota)).CreateDatabase(context.Background(), validCreate())

	// Assert
	require.ErrorIs(t, err, database.ErrQuotaExceeded)
	require.Empty(t, listLeases(t, c))
}

func TestGetLimits_ReportsDatabasesAndStorageOfTheWholeProject(t *testing.T) {
	limits := database.Limits{MaxDatabases: 4, MaxTotalStorageGB: 100, MaxHighAvailability: 1}
	c := newClient(t,
		existingDatabase(7, "a", func(d *paasv1beta1.Database) { d.Spec.StorageGB = 10 }),
		existingDatabase(8, "b", func(d *paasv1beta1.Database) { d.Spec.StorageGB = 30 }))

	got, err := newService(t, c, database.WithLimits(limits)).GetLimits(context.Background(), testProject)

	require.NoError(t, err)
	require.Equal(t, []database.ResourceLimit{
		{Resource: "databases", Limit: 4, Used: 2},
		{Resource: "database_storage_gb", Limit: 100, Used: 40},
	}, got)
}

// A request for a Project's limits names no Environment, so the cluster to read
// has to be resolved from the Project.
func TestGetLimits_ReadsTheClusterTheProjectRunsOn(t *testing.T) {
	var listed []string
	c := newClientWith(t, interceptor.Funcs{List: func(ctx context.Context, w client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
		id, _ := kubeclient.ClusterFromContext(ctx)
		listed = append(listed, id)
		return w.List(ctx, list, opts...)
	}}, existingDatabase(7, "a"))
	cluster := "c1"
	service := newService(t, c, database.WithProjectCluster(func(context.Context, string) (string, error) { return cluster, nil }))

	got, err := service.GetLimits(context.Background(), testProject)
	require.NoError(t, err)
	require.Equal(t, 1, got[0].Used)
	require.Equal(t, []string{"c1"}, listed)

	// A Project with no Environment runs nowhere and has no Database.
	cluster = ""
	got, err = service.GetLimits(context.Background(), testProject)
	require.NoError(t, err)
	require.Zero(t, got[0].Used)
	require.Len(t, listed, 1)
}
