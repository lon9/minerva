package database_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	"github.com/lon9/minerva/services/database"
)

const (
	testProject = "proj-1"
	testEnvID   = "env-uuid-1"
	testNS      = "env-" + testEnvID
)

// fakeEnvironmentDirectory stands in for Project Service's GetEnvironment.
type fakeEnvironmentDirectory struct {
	envs map[string]envensure.Info // key: projectID/environmentID
}

func (f *fakeEnvironmentDirectory) GetEnvironment(_ context.Context, projectID, environmentID string) (envensure.Info, error) {
	info, ok := f.envs[projectID+"/"+environmentID]
	if !ok {
		return envensure.Info{}, envensure.ErrEnvironmentNotFound
	}
	return info, nil
}

func newDirectory() *fakeEnvironmentDirectory {
	return &fakeEnvironmentDirectory{envs: map[string]envensure.Info{
		testProject + "/" + testEnvID: {ID: testEnvID, ProjectID: testProject, Name: "Production"},
	}}
}

// fakeQuota records ReserveDatabases calls. reserveErr refuses a reservation
// (positive delta); returnErr fails handing a unit back (negative delta).
type fakeQuota struct {
	deltas     []int
	reserveErr error
	returnErr  error
}

func (q *fakeQuota) ReserveDatabases(_ context.Context, _ string, delta int) error {
	q.deltas = append(q.deltas, delta)
	if delta > 0 {
		return q.reserveErr
	}
	return q.returnErr
}

func newScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	// CNPG's Backup is handled unstructured, so the fake client needs it registered by hand.
	scheme.AddKnownTypeWithName(database.BackupGVK, &unstructured.Unstructured{})
	list := database.BackupGVK
	list.Kind += "List"
	scheme.AddKnownTypeWithName(list, &unstructured.UnstructuredList{})
	return scheme
}

func newClientWith(t *testing.T, funcs interceptor.Funcs, objs ...client.Object) client.Client {
	t.Helper()
	return fake.NewClientBuilder().WithScheme(newScheme(t)).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.Environment{}, &paasv1beta1.Database{}).
		WithInterceptorFuncs(funcs).Build()
}

func newClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	return newClientWith(t, interceptor.Funcs{}, objs...)
}

func readyEnvironment(projectID string) *paasv1beta1.Environment {
	env := &paasv1beta1.Environment{
		Name: testNS,
		Spec: paasv1beta1.EnvironmentSpec{ProjectID: projectID, EnvironmentID: testEnvID},
	}
	apimeta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{Type: paasv1beta1.ConditionNamespaceReady, Status: metav1.ConditionTrue, Reason: "Ready"})
	return env
}

// change is a set of Database field changes in the shape the tests read best; toInput turns it
// into the Resource and update_mask that UpdateDatabase takes.
type change struct {
	ProjectID, EnvironmentID, DatabaseID string
	Etag                                 string
	DisplayName                          *string
	Version                              *string
	Plan                                 *paasv1beta1.DatabasePlan
	StorageGB                            *int32
	HighAvailability                     *bool
	DeletionProtection                   *bool
	Extensions                           *[]string
}

var testPlanProto = map[paasv1beta1.DatabasePlan]databasev1.DatabasePlan{
	paasv1beta1.DatabasePlanNano:   databasev1.DatabasePlan_DATABASE_PLAN_NANO,
	paasv1beta1.DatabasePlanSmall:  databasev1.DatabasePlan_DATABASE_PLAN_SMALL,
	paasv1beta1.DatabasePlanMedium: databasev1.DatabasePlan_DATABASE_PLAN_MEDIUM,
}

func (c change) toInput() database.UpdateInput {
	res := &databasev1.Database{Etag: c.Etag}
	var paths []string
	if c.DisplayName != nil {
		res.DisplayName = *c.DisplayName
		paths = append(paths, "display_name")
	}
	if c.Version != nil {
		res.Version = *c.Version
		paths = append(paths, "version")
	}
	if c.Plan != nil {
		// An unknown plan maps to UNSPECIFIED, which the service refuses just the same.
		res.Plan = testPlanProto[*c.Plan]
		paths = append(paths, "plan")
	}
	if c.StorageGB != nil {
		res.StorageGb = *c.StorageGB
		paths = append(paths, "storage_gb")
	}
	if c.HighAvailability != nil {
		res.HighAvailability = *c.HighAvailability
		paths = append(paths, "high_availability")
	}
	if c.DeletionProtection != nil {
		res.DeletionProtection = *c.DeletionProtection
		paths = append(paths, "deletion_protection")
	}
	if c.Extensions != nil {
		res.Extensions = *c.Extensions
		paths = append(paths, "extensions")
	}
	return database.UpdateInput{
		ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, DatabaseID: c.DatabaseID,
		Resource: res, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
	}
}

// dbID is the n-th well-formed Database id.
func dbID(n int) string { return fmt.Sprintf("db-%010d", n) }

// sequentialIDs hands out db-0000000001, db-0000000002, ...
func sequentialIDs() func() string {
	var n atomic.Int64
	return func() string { return dbID(int(n.Add(1))) }
}

// existingDatabase is a stored Database in the test Environment: db.small,
// 20 GB, version 17, deletion-protected, owned by testProject.
func existingDatabase(n int, displayName string, mutate ...func(*paasv1beta1.Database)) *paasv1beta1.Database {
	db := &paasv1beta1.Database{
		Name: dbID(n), Namespace: testNS,
		Labels: map[string]string{
			paasv1beta1.LabelProjectID:     testProject,
			paasv1beta1.LabelEnvironmentID: testEnvID,
			paasv1beta1.LabelDatabaseID:    dbID(n),
			paasv1beta1.LabelName:          displayName,
		},
		Spec: paasv1beta1.DatabaseSpec{
			Name: displayName, DisplayName: displayName, Engine: paasv1beta1.DatabaseEnginePostgres, Version: "17",
			Plan: paasv1beta1.DatabasePlanSmall, StorageGB: 20, DeletionProtection: true,
		},
	}
	for _, m := range mutate {
		m(db)
	}
	return db
}

func newService(t *testing.T, c client.Client, opts ...database.Option) *database.Service {
	t.Helper()
	return database.NewService(c, newDirectory(), append([]database.Option{database.WithIDGenerator(sequentialIDs())}, opts...)...)
}

func getDatabase(t *testing.T, c client.Client, id string) *paasv1beta1.Database {
	t.Helper()
	var db paasv1beta1.Database
	require.NoError(t, c.Get(context.Background(), client.ObjectKey{Namespace: testNS, Name: id}, &db))
	return &db
}

func listDatabases(t *testing.T, c client.Client) []paasv1beta1.Database {
	t.Helper()
	var list paasv1beta1.DatabaseList
	require.NoError(t, c.List(context.Background(), &list))
	return list.Items
}
