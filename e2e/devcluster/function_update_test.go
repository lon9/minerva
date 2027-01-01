package devcluster

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/services/function"
)

// ADR-0130 on a real apiserver: UpdateFunction takes the Kubernetes
// resourceVersion as its etag and refuses immutable changes. The fake client
// used by the unit tests does not enforce either the way etcd does.
func TestUpdateFunction_RealApiserverEnforcesEtagAndImmutableName(t *testing.T) {
	c := connectCluster(t)
	c.requireNoInClusterController(t, "paas-system", "orchestrator")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// Arrange
	projectID, environmentID := c.environmentIDs(ctx, t)
	dir := staticDirectory{info: envensure.Info{ID: environmentID, ProjectID: projectID, Name: "Production"}}
	svc := function.NewService(c.ctrl, dir)
	created, err := svc.CreateFunction(ctx, function.CreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, Name: "etag-fn",
		Settings: function.Settings{DisplayName: "first"},
	})
	require.NoError(t, err)
	update := func(resource *functionv1.Function, paths ...string) error {
		_, err := svc.UpdateFunction(ctx, function.UpdateInput{
			ProjectID: projectID, EnvironmentID: environmentID, FunctionID: created.Name,
			Resource: resource, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
		})
		return err
	}
	readEtag := func() string {
		got, err := svc.GetFunction(ctx, projectID, environmentID, created.Name)
		require.NoError(t, err)
		return etag.FromResourceVersion(got.ResourceVersion)
	}
	withDisplayName := func(name, etagValue string) *functionv1.Function {
		return &functionv1.Function{Settings: &functionv1.FunctionSettings{DisplayName: name}, Etag: etagValue}
	}
	firstEtag := readEtag()

	// Act + Assert: a fresh etag updates and moves the etag forward.
	require.NoError(t, update(withDisplayName("second", firstEtag), "settings.display_name"))
	secondEtag := readEtag()
	require.NotEqual(t, firstEtag, secondEtag)

	// Act + Assert: the etag read before that update is now stale.
	require.ErrorIs(t, update(withDisplayName("third", firstEtag), "settings.display_name"), etag.ErrMismatch)

	// Act + Assert: renaming is refused even with a fresh etag.
	require.ErrorIs(t, update(&functionv1.Function{Name: "renamed", Etag: secondEtag}, "name"), fieldmask.ErrImmutable)

	// Act + Assert: naming the current value is accepted (idempotent apply).
	// The Orchestrator in the dev stack also writes the Function, which moves
	// resourceVersion, so read the etag again.
	resource := withDisplayName("fourth", readEtag())
	resource.Name = "etag-fn"
	require.NoError(t, update(resource, "name", "settings.display_name"))

	// Assert: nothing from the refused calls leaked into the stored object.
	got, err := svc.GetFunction(ctx, projectID, environmentID, created.Name)
	require.NoError(t, err)
	require.Equal(t, "fourth", got.Spec.DisplayName)
	require.Equal(t, "etag-fn", got.Spec.Name)
}
