package e2e

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	projectdbtest "github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/project"
)

// allowAllAuthz grants every permission; the authorization denials are covered by the
// service tests, this test is about what reaches Postgres.
type allowAllAuthz struct{}

func (allowAllAuthz) CheckPermission(context.Context, *iamv1.CheckPermissionRequest, ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	return &iamv1.CheckPermissionResponse{Allowed: true}, nil
}

func updateEnvironmentReq(projectID, environmentID string, resource *projectv1.Environment) *projectv1.UpdateEnvironmentRequest {
	return updateEnvironmentReqWithMask(projectID, environmentID, resource, "name")
}

func updateEnvironmentReqWithMask(projectID, environmentID string, resource *projectv1.Environment, paths ...string) *projectv1.UpdateEnvironmentRequest {
	req := &projectv1.UpdateEnvironmentRequest{
		ProjectId: projectID, EnvironmentId: environmentID, Resource: resource,
		UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
	}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

// TestEnvironmentUpdate_EtagGuardsRenameInPostgres drives UpdateEnvironment through the
// Connect server on a real Postgres (ADR-0130): the etag from a read renames the
// Environment and advances the etag, a stale etag is ABORTED and leaves the row alone, an
// update without an etag is refused, and another Project's id cannot rename it.
func TestEnvironmentUpdate_EtagGuardsRenameInPostgres(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := projectdbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	environments := projectrepo.NewEnvironmentRepository(pool)
	srv := project.NewServer(nil, project.NewEnvironmentService(environments), nil, allowAllAuthz{})
	proj, err := projects.Create(ctx, "e2e-env-update", "user-1", "org-1")
	require.NoError(t, err)
	other, err := projects.Create(ctx, "e2e-env-other", "user-1", "org-1")
	require.NoError(t, err)
	env, err := environments.Create(ctx, proj.ID, "staging", nil)
	require.NoError(t, err)
	firstEtag := etag.FromTime(env.UpdatedAt)

	// Act
	renamed, err := srv.UpdateEnvironment(connecttest.WithRequest(t, ctx, updateEnvironmentReq(proj.ID, env.ID, &projectv1.Environment{Name: "qa", Etag: firstEtag})))
	require.NoError(t, err)
	_, staleErr := srv.UpdateEnvironment(connecttest.WithRequest(t, ctx, updateEnvironmentReq(proj.ID, env.ID, &projectv1.Environment{Name: "stale", Etag: firstEtag})))
	_, foreignErr := srv.UpdateEnvironment(connecttest.WithRequest(t, ctx, updateEnvironmentReq(other.ID, env.ID, &projectv1.Environment{Name: "hijack", Etag: firstEtag})))
	_, omittedErr := srv.UpdateEnvironment(connecttest.WithRequest(t, ctx, updateEnvironmentReq(proj.ID, env.ID, &projectv1.Environment{Name: "blind"})))
	latest, err := srv.UpdateEnvironment(connecttest.WithRequest(t, ctx, updateEnvironmentReq(proj.ID, env.ID, &projectv1.Environment{Name: "prod", Etag: renamed.GetEtag()})))
	require.NoError(t, err)
	stored, err := environments.Get(ctx, env.ID)
	require.NoError(t, err)

	// Assert
	require.Equal(t, "qa", renamed.GetName())
	require.NotEqual(t, firstEtag, renamed.GetEtag(), "an update advances the etag")
	require.Equal(t, connect.CodeAborted, connect.CodeOf(staleErr))
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(foreignErr))
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(omittedErr))
	require.Equal(t, "prod", latest.GetName())
	require.Equal(t, "prod", stored.Name, "the rejected calls left no trace")
	require.Equal(t, proj.ID, stored.ProjectID)
}

// TestEnvironmentLabels_ManagedByRoundTripsThroughPostgres drives the reserved
// paas.dev/managed-by label (ADR-0130 decision 16) through the Connect server on a real
// Postgres: it is stored at creation, a labels-only update keeps the name and advances the
// etag, a rename keeps the label, and any other key is refused without touching the row.
func TestEnvironmentLabels_ManagedByRoundTripsThroughPostgres(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := projectdbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	environments := projectrepo.NewEnvironmentRepository(pool)
	srv := project.NewServer(nil, project.NewEnvironmentService(environments), nil, allowAllAuthz{})
	proj, err := projects.Create(ctx, "e2e-env-labels", "user-1", "org-1")
	require.NoError(t, err)
	create := &projectv1.CreateEnvironmentRequest{
		ProjectId: proj.ID, Name: "staging", Labels: map[string]string{managedlabel.Key: "stack-a"},
	}
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set(forwardauth.HeaderPrincipalType, "user")
	info.RequestHeader().Set(forwardauth.HeaderPrincipalID, "user-1")

	// Act
	created, err := srv.CreateEnvironment(connecttest.WithRequest(t, ctx, create))
	require.NoError(t, err)
	relabeled, err := srv.UpdateEnvironment(connecttest.WithRequest(t, ctx, updateEnvironmentReqWithMask(proj.ID, created.GetEnvironmentId(),
		&projectv1.Environment{Etag: created.GetEtag(), Labels: map[string]string{managedlabel.Key: "stack-b"}}, "labels")))
	require.NoError(t, err)
	renamed, err := srv.UpdateEnvironment(connecttest.WithRequest(t, ctx, updateEnvironmentReq(proj.ID, created.GetEnvironmentId(),
		&projectv1.Environment{Name: "qa", Etag: relabeled.GetEtag()})))
	require.NoError(t, err)
	_, badKeyErr := srv.UpdateEnvironment(connecttest.WithRequest(t, ctx, updateEnvironmentReqWithMask(proj.ID, created.GetEnvironmentId(),
		&projectv1.Environment{Etag: renamed.GetEtag(), Labels: map[string]string{"team": "x"}}, "labels")))
	cleared, err := srv.UpdateEnvironment(connecttest.WithRequest(t, ctx, updateEnvironmentReqWithMask(proj.ID, created.GetEnvironmentId(),
		&projectv1.Environment{Etag: renamed.GetEtag()}, "labels")))
	require.NoError(t, err)
	stored, err := environments.Get(ctx, created.GetEnvironmentId())
	require.NoError(t, err)

	// Assert
	require.Equal(t, "stack-a", created.GetLabels()[managedlabel.Key])
	require.Equal(t, "staging", relabeled.GetName(), "a labels-only update keeps the name")
	require.Equal(t, "stack-b", relabeled.GetLabels()[managedlabel.Key])
	require.NotEqual(t, created.GetEtag(), relabeled.GetEtag(), "a labels change advances the etag")
	require.Equal(t, "qa", renamed.GetName())
	require.Equal(t, "stack-b", renamed.GetLabels()[managedlabel.Key], "a rename keeps the label")
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(badKeyErr))
	require.Empty(t, cleared.GetLabels())
	require.Empty(t, stored.Labels, "the rejected call left no trace and the clear persisted")
	require.Equal(t, "qa", stored.Name)
}
