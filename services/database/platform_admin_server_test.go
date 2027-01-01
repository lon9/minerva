package database_test

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/services/database"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

func operatorRequest[T any](msg *T) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "op-1")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")
	return req
}

type fakeLister struct {
	items []database.Summary
	next  string
	err   error

	calls                int
	gotProject, gotToken string
	gotPageSize          int
}

func (f *fakeLister) ListAcrossProjects(_ context.Context, projectID string, pageSize int, token string) ([]database.Summary, string, error) {
	f.calls++
	f.gotProject, f.gotPageSize, f.gotToken = projectID, pageSize, token
	return f.items, f.next, f.err
}

type fakeStopper struct {
	err                    error
	calls                  int
	gotProject, gotEnv, id string
	gotReason              string
}

func (f *fakeStopper) ForceStopDatabase(_ context.Context, projectID, envID, id, reason string) (*paasv1beta1.Database, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.id, f.gotReason = projectID, envID, id, reason
	return existingDatabase(1, "orders-db"), f.err
}

func TestPlatformAdminServer_AdmitsATrustedSystemService(t *testing.T) {
	asTrusted := func(h http.Header) {
		h.Set(forwardauth.HeaderPrincipalType, "service_account")
		h.Set(forwardauth.HeaderPrincipalID, "sa-automation")
		h.Del(forwardauth.HeaderPrincipalOperator)
		h.Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	}
	t.Run("ListDatabasesAcrossProjects", func(t *testing.T) {
		// Arrange
		lister := &fakeLister{}
		s := database.NewPlatformAdminServer(lister, &fakeStopper{})
		req := operatorRequest(&databasev1.ListDatabasesAcrossProjectsRequest{})
		asTrusted(connecttest.Header(req))

		// Act
		_, err := s.ListDatabasesAcrossProjects(connecttest.WithRequest(t, context.Background(), req))

		// Assert
		require.NoError(t, err)
		require.Equal(t, 1, lister.calls)
	})
	t.Run("ForceStopDatabase", func(t *testing.T) {
		// Arrange
		stopper := &fakeStopper{}
		s := database.NewPlatformAdminServer(&fakeLister{}, stopper)
		req := operatorRequest(&databasev1.ForceStopDatabaseRequest{ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1), Reason: "abuse report"})
		asTrusted(connecttest.Header(req))

		// Act
		_, err := s.ForceStopDatabase(connecttest.WithRequest(t, context.Background(), req))

		// Assert
		require.NoError(t, err)
		require.Equal(t, 1, stopper.calls)
	})
}

func TestPlatformAdminServer_DeniesEveryCallerThatIsNotAnOperator(t *testing.T) {
	deny := map[string]func(*databasev1.ListDatabasesAcrossProjectsRequest){
		"no identity headers": func(r *databasev1.ListDatabasesAcrossProjectsRequest) {
			connecttest.Header(r).Del(forwardauth.HeaderPrincipalType)
			connecttest.Header(r).Del(forwardauth.HeaderPrincipalID)
			connecttest.Header(r).Del(forwardauth.HeaderPrincipalOperator)
		},
		"tenant user": func(r *databasev1.ListDatabasesAcrossProjectsRequest) {
			connecttest.Header(r).Del(forwardauth.HeaderPrincipalOperator)
		},
	}
	for name, mutate := range deny {
		t.Run("ListDatabasesAcrossProjects: "+name, func(t *testing.T) {
			// Arrange
			lister := &fakeLister{}
			s := database.NewPlatformAdminServer(lister, &fakeStopper{})
			req := operatorRequest(&databasev1.ListDatabasesAcrossProjectsRequest{})
			mutate(req)

			// Act
			_, err := s.ListDatabasesAcrossProjects(connecttest.WithRequest(t, context.Background(), req))

			// Assert
			require.Error(t, err)
			require.NotEqual(t, connect.CodeInternal, connect.CodeOf(err))
			require.Zero(t, lister.calls)
		})
	}
	t.Run("ForceStopDatabase: tenant user", func(t *testing.T) {
		// Arrange
		stopper := &fakeStopper{}
		s := database.NewPlatformAdminServer(&fakeLister{}, stopper)
		req := ordinaryUserRequest(&databasev1.ForceStopDatabaseRequest{ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1)})

		// Act
		_, err := s.ForceStopDatabase(connecttest.WithRequest(t, context.Background(), req))

		// Assert
		require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
		require.Zero(t, stopper.calls, "a tenant must never stop a Database through the operator surface")
	})
}

func TestPlatformAdminServer_ListDatabasesAcrossProjects_ForwardsFiltersAndConvertsEachSummary(t *testing.T) {
	// Arrange
	db := existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) {
		d.Spec.HighAvailability, d.Spec.Suspended = true, true
		d.Status.Phase = paasv1beta1.DatabasePhaseStopped
	})
	lister := &fakeLister{items: []database.Summary{{ClusterID: "c1", Database: *db}}, next: "tok-2"}
	s := database.NewPlatformAdminServer(lister, &fakeStopper{})

	// Act
	resp, err := s.ListDatabasesAcrossProjects(connecttest.WithRequest(t, context.Background(), operatorRequest(&databasev1.ListDatabasesAcrossProjectsRequest{
		ProjectId: testProject, PageSize: 10, PageToken: "tok-1",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, testProject, lister.gotProject)
	require.Equal(t, 10, lister.gotPageSize)
	require.Equal(t, "tok-1", lister.gotToken)
	require.Equal(t, "tok-2", resp.GetNextPageToken())
	require.Len(t, resp.GetDatabases(), 1)
	got := resp.GetDatabases()[0]
	require.Equal(t, dbID(1), got.GetDatabaseId())
	require.Equal(t, testProject, got.GetProjectId())
	require.Equal(t, testEnvID, got.GetEnvironmentId())
	require.Equal(t, "c1", got.GetClusterId())
	require.Equal(t, "orders-db", got.GetDisplayName())
	require.Equal(t, databasev1.DatabasePlan_DATABASE_PLAN_SMALL, got.GetPlan())
	require.True(t, got.GetHighAvailability())
	require.True(t, got.GetSuspended())
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, got.GetPhase())
}

func TestPlatformAdminServer_ListDatabasesAcrossProjects_AFailureIsAnErrorNeverAShorterList(t *testing.T) {
	// Arrange
	s := database.NewPlatformAdminServer(&fakeLister{err: errors.New("cluster c2 unreachable")}, &fakeStopper{})

	// Act
	resp, err := s.ListDatabasesAcrossProjects(connecttest.WithRequest(t, context.Background(), operatorRequest(&databasev1.ListDatabasesAcrossProjectsRequest{})))

	// Assert
	require.Nil(t, resp)
	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
	require.NotContains(t, err.Error(), "unreachable", "cluster detail stays in the server log")
}

func TestPlatformAdminServer_ForceStopDatabase_StopsTheNamedDatabaseAndAuditsIt(t *testing.T) {
	// Arrange
	stopper := &fakeStopper{}
	rec := &captureRecorder{}
	s := database.NewPlatformAdminServer(&fakeLister{}, stopper, database.WithPlatformAuditRecorder(rec))

	// Act
	_, err := s.ForceStopDatabase(connecttest.WithRequest(t, context.Background(), operatorRequest(&databasev1.ForceStopDatabaseRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1), Reason: "abuse report #42",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, [3]string{testProject, testEnvID, dbID(1)}, [3]string{stopper.gotProject, stopper.gotEnv, stopper.id})
	require.Equal(t, "abuse report #42", stopper.gotReason)
	require.Len(t, rec.events, 1)
	e := rec.events[0]
	require.Equal(t, "database.databases.forceStop", e.Action)
	require.Equal(t, auditlog.ActorOperator, e.ActorType)
	require.Equal(t, "op-1", e.ActorID)
	require.Equal(t, testProject, e.ProjectID, "the tenant can see an operator stopped its Database")
	require.Equal(t, dbID(1), e.ResourceID)
	require.Contains(t, e.Metadata, "abuse report #42", "the tenant sees why the Operator stopped its Database")
}

func TestPlatformAdminServer_ForceStopDatabase_RejectsABlankReasonWithoutStopping(t *testing.T) {
	for _, reason := range []string{"", "   "} {
		// Arrange
		stopper := &fakeStopper{}
		rec := &captureRecorder{}
		s := database.NewPlatformAdminServer(&fakeLister{}, stopper, database.WithPlatformAuditRecorder(rec))

		// Act
		_, err := s.ForceStopDatabase(connecttest.WithRequest(t, context.Background(), operatorRequest(&databasev1.ForceStopDatabaseRequest{
			ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1), Reason: reason,
		})))

		// Assert
		require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		require.Empty(t, stopper.id, "nothing is stopped without a reason")
		require.Empty(t, rec.events)
	}
}

func TestPlatformAdminServer_ForceStopDatabase_ReportsAMissingDatabaseAndRecordsNothing(t *testing.T) {
	// Arrange
	stopper := &fakeStopper{err: database.ErrDatabaseNotFound}
	rec := &captureRecorder{}
	s := database.NewPlatformAdminServer(&fakeLister{}, stopper, database.WithPlatformAuditRecorder(rec))

	// Act
	_, err := s.ForceStopDatabase(connecttest.WithRequest(t, context.Background(), operatorRequest(&databasev1.ForceStopDatabaseRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1), Reason: "abuse report #42",
	})))

	// Assert
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	require.Empty(t, rec.events)
}

func TestAcrossProjectsLister_ListsEveryClusterInAStableOrderAndPages(t *testing.T) {
	// Arrange
	c1 := newClient(t, existingDatabase(2, "b"), existingDatabase(1, "a"))
	c2 := newClient(t, existingDatabase(3, "c"), existingDatabase(4, "d", inProject("proj-other")))
	routed := kubeclient.NewRouted(fakeClusters{clients: map[string]client.Client{"c1": c1, "c2": c2}})
	lister := database.NewAcrossProjectsLister(routed, kubeclient.StaticClusters("c1", "c2"))

	// Act
	first, next, err := lister.ListAcrossProjects(context.Background(), "", 3, "")
	require.NoError(t, err)
	second, last, err := lister.ListAcrossProjects(context.Background(), "", 3, next)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"c1/" + dbID(1), "c1/" + dbID(2), "c2/" + dbID(3)}, summaryKeys(first))
	require.NotEmpty(t, next)
	require.Equal(t, []string{"c2/" + dbID(4)}, summaryKeys(second))
	require.Empty(t, last)
}

func TestAcrossProjectsLister_NarrowsToOneProject(t *testing.T) {
	// Arrange
	c1 := newClient(t, existingDatabase(1, "a"), existingDatabase(2, "b", inProject("proj-other")))
	routed := kubeclient.NewRouted(fakeClusters{clients: map[string]client.Client{"c1": c1}})

	// Act
	items, _, err := database.NewAcrossProjectsLister(routed, kubeclient.StaticClusters("c1")).ListAcrossProjects(context.Background(), "proj-other", 0, "")

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"c1/" + dbID(2)}, summaryKeys(items))
}

func TestAcrossProjectsLister_AnUnreachableClusterFailsTheCallInsteadOfShorteningTheList(t *testing.T) {
	// Arrange
	routed := kubeclient.NewRouted(fakeClusters{
		clients:     map[string]client.Client{"c1": newClient(t, existingDatabase(1, "a")), "c2": newClient(t)},
		unreachable: map[string]bool{"c2": true},
	})

	// Act
	_, _, err := database.NewAcrossProjectsLister(routed, kubeclient.StaticClusters("c1", "c2")).ListAcrossProjects(context.Background(), "", 0, "")

	// Assert
	require.Error(t, err)
	require.Contains(t, err.Error(), "c2")
}

func TestAcrossProjectsLister_RejectsAMalformedPageToken(t *testing.T) {
	// Arrange
	routed := kubeclient.NewRouted(fakeClusters{clients: map[string]client.Client{"c1": newClient(t)}})

	// Act
	_, _, err := database.NewAcrossProjectsLister(routed, kubeclient.StaticClusters("c1")).ListAcrossProjects(context.Background(), "", 0, "%%%")

	// Assert
	require.ErrorIs(t, err, database.ErrInvalidArgument)
}

func summaryKeys(items []database.Summary) []string {
	keys := make([]string, len(items))
	for i := range items {
		keys[i] = items[i].ClusterID + "/" + items[i].Database.Name
	}
	return keys
}

func TestAcrossProjectsLister_ListsClustersInParallel(t *testing.T) {
	// Arrange: each List waits for the other cluster's List, so a sequential walk never gets past
	// the first cluster.
	var entered sync.WaitGroup
	entered.Add(2)
	c := newClientWith(t, interceptor.Funcs{
		List: func(ctx context.Context, cl client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			entered.Done()
			done := make(chan struct{})
			go func() { entered.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				return errors.New("the other cluster was never listed concurrently")
			}
			return cl.List(ctx, list, opts...)
		},
	}, &paasv1beta1.Database{ObjectMeta: metav1.ObjectMeta{Namespace: "env-a", Name: "db-1"}})
	l := database.NewAcrossProjectsLister(c, kubeclient.StaticClusters("c1", "c2"))

	// Act
	got, _, err := l.ListAcrossProjects(context.Background(), "", 0, "")

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, "c1", got[0].ClusterID)
	require.Equal(t, "c2", got[1].ClusterID)
}

func TestAcrossProjectsLister_NamesTheFailingCluster(t *testing.T) {
	// Arrange
	c := newClientWith(t, interceptor.Funcs{
		List: func(ctx context.Context, cl client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			return errors.New("apiserver down")
		},
	})
	l := database.NewAcrossProjectsLister(c, kubeclient.StaticClusters("c1"))

	// Act
	_, _, err := l.ListAcrossProjects(context.Background(), "", 0, "")

	// Assert
	require.ErrorContains(t, err, "cluster c1")
}
