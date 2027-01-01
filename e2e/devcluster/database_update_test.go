package devcluster

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	"github.com/lon9/minerva/services/database"
)

// ADR-0130 on a real apiserver: UpdateDatabase takes the Kubernetes
// resourceVersion as its etag and refuses immutable changes. Only the Database
// CRD is touched, so CloudNativePG is not needed.
func TestUpdateDatabase_RealApiserverEnforcesEtagAndImmutableName(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := c.ctrl.List(ctx, &paasv1beta1.DatabaseList{}, client.Limit(1)); err != nil {
		t.Skipf("Database CRD (databases.paas.dev) is not installed: %v", err)
	}

	// Arrange
	projectID, environmentID := c.environmentIDs(ctx, t)
	dir := staticDirectory{info: envensure.Info{ID: environmentID, ProjectID: projectID, Name: "Production"}}
	svc := database.NewService(c.ctrl, dir)
	created, err := svc.CreateDatabase(ctx, database.CreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, Name: "etag-db", DisplayName: "first",
		Plan: paasv1beta1.DatabasePlanNano, StorageGB: 1,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		created.Finalizers = nil
		_ = c.ctrl.Update(context.Background(), created)
		_ = c.ctrl.Delete(context.Background(), created)
	})
	update := func(resource *databasev1.Database, paths ...string) error {
		_, err := svc.UpdateDatabase(ctx, database.UpdateInput{
			ProjectID: projectID, EnvironmentID: environmentID, DatabaseID: created.Name,
			Resource: resource, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
		})
		return err
	}
	read := func() *paasv1beta1.Database {
		got, err := svc.GetDatabase(ctx, projectID, environmentID, created.Name)
		require.NoError(t, err)
		return got
	}
	// The Orchestrator in the dev stack writes the new Database too (finalizer,
	// status), so an etag can go stale before it is used. Retry a "fresh" update
	// on a mismatch; the stale-etag assertions below stay strict.
	updateFresh := func(build func(etag string) *databasev1.Database, paths ...string) (usedEtag string) {
		require.Eventually(t, func() bool {
			usedEtag = etag.FromResourceVersion(read().ResourceVersion)
			err := update(build(usedEtag), paths...)
			if err != nil {
				t.Logf("retrying after: %v", err)
			}
			return err == nil
		}, 30*time.Second, 200*time.Millisecond)
		return usedEtag
	}

	// Act + Assert: a fresh etag updates and moves the etag forward.
	firstEtag := updateFresh(func(e string) *databasev1.Database {
		return &databasev1.Database{DisplayName: "second", Etag: e}
	}, "display_name")
	secondEtag := etag.FromResourceVersion(read().ResourceVersion)
	require.NotEqual(t, firstEtag, secondEtag)

	// Act + Assert: the etag read before that update is now stale.
	require.ErrorIs(t, update(&databasev1.Database{DisplayName: "third", Etag: firstEtag}, "display_name"), etag.ErrMismatch)

	// Act + Assert: renaming is refused even with a fresh etag.
	require.ErrorIs(t, update(&databasev1.Database{Name: "renamed", Etag: secondEtag}, "name"), fieldmask.ErrImmutable)

	// Act + Assert: naming the current value is accepted (idempotent apply).
	updateFresh(func(e string) *databasev1.Database {
		return &databasev1.Database{Name: "etag-db", DisplayName: "fourth", Etag: e}
	}, "name", "display_name")

	// Assert: nothing from the refused calls leaked into the stored object.
	got := read()
	require.Equal(t, "fourth", got.Spec.DisplayName)
	require.Equal(t, "etag-db", got.Spec.Name)
}
