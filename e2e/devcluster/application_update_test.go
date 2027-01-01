package devcluster

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
)

// ADR-0130 on a real apiserver: UpdateApplication takes the Kubernetes
// resourceVersion as its etag and refuses immutable changes. The fake client
// used by the unit tests does not enforce either the way etcd does.
func TestUpdateApplication_RealApiserverEnforcesEtagAndImmutableName(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// Arrange
	projectID, environmentID := c.environmentIDs(ctx, t)
	dir := staticDirectory{info: envensure.Info{ID: environmentID, ProjectID: projectID, Name: "Production"}}
	svc := application.NewService(c.ctrl, dir)
	created, err := svc.CreateApplication(ctx, application.CreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, DisplayName: "first", Kind: paasv1beta1.ApplicationKindWeb, Name: "etag-app",
	})
	require.NoError(t, err)
	update := func(resource *applicationv1.Application, paths ...string) (*paasv1beta1.Application, error) {
		return svc.UpdateApplication(ctx, application.UpdateInput{
			ProjectID: projectID, EnvironmentID: environmentID, ApplicationID: created.Name,
			Resource: resource, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
		})
	}
	readEtag := func() string {
		got, err := svc.GetApplication(ctx, projectID, environmentID, created.Name)
		require.NoError(t, err)
		return etag.FromResourceVersion(got.ResourceVersion)
	}
	// The Orchestrator in the dev stack also writes the Application (status,
	// finalizers), which moves resourceVersion between a read and an update.
	// Retry a "fresh" update on a mismatch; the stale-etag assertions below stay strict.
	updateFresh := func(build func(etag string) *applicationv1.Application, paths ...string) (updated *paasv1beta1.Application, usedEtag string) {
		require.Eventually(t, func() bool {
			usedEtag = readEtag()
			updated, err = update(build(usedEtag), paths...)
			if err != nil {
				t.Logf("retrying after: %v", err)
			}
			return err == nil
		}, 30*time.Second, 200*time.Millisecond)
		return updated, usedEtag
	}

	// Act + Assert: a fresh etag updates and moves the etag forward.
	updated, firstEtag := updateFresh(func(e string) *applicationv1.Application {
		return &applicationv1.Application{DisplayName: "second", Etag: e}
	}, "display_name")
	require.Equal(t, "second", updated.Spec.DisplayName)
	secondEtag := readEtag()
	require.NotEqual(t, firstEtag, secondEtag)

	// Act + Assert: the etag read before that update is now stale.
	_, err = update(&applicationv1.Application{DisplayName: "third", Etag: firstEtag}, "display_name")
	require.ErrorIs(t, err, etag.ErrMismatch)

	// Act + Assert: renaming is refused even with a fresh etag.
	_, err = update(&applicationv1.Application{Name: "renamed", Etag: secondEtag}, "name")
	require.ErrorIs(t, err, fieldmask.ErrImmutable)

	// Act + Assert: naming the current value is accepted (idempotent apply).
	updateFresh(func(e string) *applicationv1.Application {
		return &applicationv1.Application{Name: "etag-app", DisplayName: "fourth", Etag: e}
	}, "name", "display_name")

	// Assert: nothing from the refused calls leaked into the stored object.
	got, err := svc.GetApplication(ctx, projectID, environmentID, created.Name)
	require.NoError(t, err)
	require.Equal(t, "fourth", got.Spec.DisplayName)
	require.Equal(t, "etag-app", got.Spec.Name)
}
