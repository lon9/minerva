package devcluster

import (
	"context"
	"testing"
	"time"
	"uuid"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/application"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/project"
)

// platformMissingFinder is application-admin's MissingFinder wired straight to Project Service's
// PlatformServer (the same handler cmd/project-admin serves), called as a trusted system service.
type platformMissingFinder struct{ srv *project.PlatformServer }

func (f platformMissingFinder) FindMissingResources(ctx context.Context, projectIDs, environmentIDs []string) ([]string, []string, error) {
	req := &projectv1.FindMissingResourcesRequest{ProjectIds: projectIDs, EnvironmentIds: environmentIDs}
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set(forwardauth.HeaderPrincipalType, "service_account")
	info.RequestHeader().Set(forwardauth.HeaderPrincipalID, "application-sa")
	info.RequestHeader().Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	resp, err := f.srv.FindMissingResources(connecttest.ServerContext(ctx), req)
	if err != nil {
		return nil, nil, err
	}
	return resp.GetMissingProjectIds(), resp.GetMissingEnvironmentIds(), nil
}

type nopEnabler struct{}

func (nopEnabler) EnableCoreServicesForInternalProject(context.Context) error { return nil }

type projectStates struct {
	repo *projectrepo.ProjectRepository
}

func (s projectStates) GetProject(ctx context.Context, id string) (projectrepo.Project, error) {
	return s.repo.Get(ctx, id)
}

// orphanFixture is a real apiserver plus a real Project Service database holding one live Project
// (+Environment) and one DELETED Project (+Environment).
type orphanFixture struct {
	reporter *application.OrphanReporter
	live     orphanOwner
	gone     orphanOwner
	// apply creates an Environment and an Application CRD for the ids and returns the
	// Application's name. Both are removed when the test ends.
	apply func(projectID, environmentID string) string
}

type orphanOwner struct{ projectID, environmentID string }

func newOrphanFixture(ctx context.Context, t *testing.T, c *cluster) orphanFixture {
	t.Helper()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	environments := projectrepo.NewEnvironmentRepository(pool)
	live, err := projects.Create(ctx, "live", "user-1", "org-1")
	require.NoError(t, err)
	liveEnv, err := environments.Create(ctx, live.ID, "prod", nil)
	require.NoError(t, err)
	gone, err := projects.Create(ctx, "gone", "user-1", "org-1")
	require.NoError(t, err)
	goneEnv, err := environments.Create(ctx, gone.ID, "prod", nil)
	require.NoError(t, err)
	require.NoError(t, projects.RequestDeletion(ctx, gone.ID, time.Now()))
	require.NoError(t, projects.MarkDeleting(ctx, gone.ID))
	require.NoError(t, projects.MarkDeleted(ctx, gone.ID))
	srv, err := project.NewPlatformServer(nopEnabler{}, projectStates{projects},
		project.WithResourceExistenceChecker(project.NewResourceExistenceChecker(projects, environments)))
	require.NoError(t, err)

	apply := func(projectID, environmentID string) string {
		t.Helper()
		ns := paasv1beta1.NamespaceName(environmentID)
		require.NoError(t, c.ctrl.Create(ctx, &paasv1beta1.Environment{
			Name: ns,
			Spec: paasv1beta1.EnvironmentSpec{ProjectID: projectID, EnvironmentID: environmentID},
		}))
		app := &paasv1beta1.Application{
			Name: "app-" + uuid.New().String()[:8], Namespace: ns,
			Labels: map[string]string{paasv1beta1.LabelProjectID: projectID, paasv1beta1.LabelEnvironmentID: environmentID},
			Spec:   paasv1beta1.ApplicationSpec{Name: "orphan-probe", DisplayName: "orphan-probe", Kind: paasv1beta1.ApplicationKindWeb},
		}
		// No reconciler runs here, so the Environment's own Namespace does not exist; the
		// Application goes in paas-system, carrying the labels the report reads.
		app.Namespace = webhookNamespace
		require.NoError(t, c.ctrl.Create(ctx, app))
		t.Cleanup(func() {
			bg := context.Background()
			_ = c.ctrl.Delete(bg, app)
			_ = c.ctrl.Delete(bg, &paasv1beta1.Environment{Name: ns})
		})
		return app.Name
	}
	return orphanFixture{
		reporter: application.NewOrphanReporter(c.ctrl, platformMissingFinder{srv}),
		live:     orphanOwner{live.ID, liveEnv.ID},
		gone:     orphanOwner{gone.ID, goneEnv.ID},
		apply:    apply,
	}
}

// The orphan report (ADR-0082) against a real apiserver and a real Project Service database:
// CRDs whose Project is unknown or DELETED, or whose Environment is gone, are counted; CRDs
// of live Projects are not. The cluster may hold leftovers from other runs, so the assertion
// is on the change in the counts caused by the CRDs this test creates.
func TestOrphanReport_RealClusterAndRealProjectServiceCountOnlyOrphans(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// Arrange: Project Service with one live Project (+Environment) and one DELETED Project.
	f := newOrphanFixture(ctx, t, c)
	before, err := f.reporter.Report(ctx)
	require.NoError(t, err)

	// Arrange: an Application CRD for each of: live Project, DELETED Project, never-existed Project.
	f.apply(f.live.projectID, f.live.environmentID)
	f.apply(f.gone.projectID, f.gone.environmentID)
	f.apply(uuid.New().String(), uuid.New().String())

	// Act
	after, err := f.reporter.Report(ctx)

	// Assert: two of the three Environments and two of the three Applications are orphans.
	require.NoError(t, err)
	require.Equal(t, 2, after["Environment"]-before["Environment"], "DELETED and never-existed Projects' Environments")
	require.Equal(t, 2, after["Application"]-before["Application"], "DELETED and never-existed Projects' Applications")
	require.Equal(t, 0, after["Build"]-before["Build"])
	require.Equal(t, 0, after["Release"]-before["Release"])
}

// What the Operator Console shows (ADR-0082 Decision 4): ListOrphanedResources, called as an
// Operator, names the orphaned Application and says which owner is gone, and does not list the
// live Project's Application. A tenant user is refused.
func TestOrphanReport_OperatorListNamesTheOrphanedApplicationsAndOmitsLiveOnes(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// Arrange
	f := newOrphanFixture(ctx, t, c)
	liveApp := f.apply(f.live.projectID, f.live.environmentID)
	deletedApp := f.apply(f.gone.projectID, f.gone.environmentID)
	neverExisted := orphanOwner{uuid.New().String(), uuid.New().String()}
	unknownApp := f.apply(neverExisted.projectID, neverExisted.environmentID)
	server := application.NewPlatformAdminServer(f.reporter)
	operator := func() *applicationv1.ListOrphanedResourcesRequest {
		req := &applicationv1.ListOrphanedResourcesRequest{}
		connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
		connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "op-1")
		connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")
		return req
	}

	// Act
	resp, err := server.ListOrphanedResources(connecttest.WithRequest(t, ctx, operator()))
	_, tenantErr := server.ListOrphanedResources(connecttest.WithRequest(t, ctx, &applicationv1.ListOrphanedResourcesRequest{}))

	// Assert
	require.NoError(t, err)
	apps := map[string]*applicationv1.OrphanedResource{}
	for _, r := range resp.GetResources() {
		if r.GetKind() == "Application" {
			apps[r.GetName()] = r
		}
	}
	require.NotContains(t, apps, liveApp, "a live Project's Application is not an orphan")
	require.Contains(t, apps, deletedApp)
	require.Contains(t, apps, unknownApp)
	require.True(t, apps[deletedApp].GetProjectMissing(), "a DELETED Project counts as missing")
	require.False(t, apps[deletedApp].GetEnvironmentMissing())
	require.Equal(t, f.gone.projectID, apps[deletedApp].GetProjectId())
	require.Equal(t, f.gone.environmentID, apps[deletedApp].GetEnvironmentId())
	require.Equal(t, webhookNamespace, apps[deletedApp].GetNamespace())
	require.NotNil(t, apps[deletedApp].GetCreateTime())
	require.True(t, apps[unknownApp].GetProjectMissing())
	require.True(t, apps[unknownApp].GetEnvironmentMissing(), "an id Project Service never had is missing too")
	require.Error(t, tenantErr)
}
