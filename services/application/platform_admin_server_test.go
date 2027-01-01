package application_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

type fakeOrphanFinder struct {
	report application.OrphanReport
	err    error
	calls  int
}

func (f *fakeOrphanFinder) Find(context.Context) (application.OrphanReport, error) {
	f.calls++
	return f.report, f.err
}

func operatorRequest() *applicationv1.ListOrphanedResourcesRequest {
	req := &applicationv1.ListOrphanedResourcesRequest{}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "op-1")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")
	return req
}

func orphan(kind, name string) application.OrphanedResource {
	return application.OrphanedResource{Kind: kind, Name: name, ProjectID: "p-1", EnvironmentID: "e-1", ProjectMissing: true}
}

func TestPlatformAdminServer_ListOrphanedResources_AdmitsATrustedSystemService(t *testing.T) {
	// Arrange: platform automation drives the SDK as a trusted service account
	finder := &fakeOrphanFinder{}
	s := application.NewPlatformAdminServer(finder)
	req := operatorRequest()
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Del(forwardauth.HeaderPrincipalOperator)
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")

	// Act
	_, err := s.ListOrphanedResources(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	require.NoError(t, err)
	require.Equal(t, 1, finder.calls)
}

func TestPlatformAdminServer_ListOrphanedResources_DeniesEveryCallerThatIsNotAnOperator(t *testing.T) {
	tests := map[string]func(*applicationv1.ListOrphanedResourcesRequest){
		"no identity headers": func(r *applicationv1.ListOrphanedResourcesRequest) {
			connecttest.Header(r).Del(forwardauth.HeaderPrincipalType)
			connecttest.Header(r).Del(forwardauth.HeaderPrincipalID)
			connecttest.Header(r).Del(forwardauth.HeaderPrincipalOperator)
		},
		"tenant user": func(r *applicationv1.ListOrphanedResourcesRequest) {
			connecttest.Header(r).Del(forwardauth.HeaderPrincipalOperator)
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			finder := &fakeOrphanFinder{}
			s := application.NewPlatformAdminServer(finder)
			req := operatorRequest()
			mutate(req)

			// Act
			_, err := s.ListOrphanedResources(connecttest.WithRequest(t, context.Background(), req))

			// Assert: the scan reads every tenant's CRDs, so it must not run.
			require.Error(t, err)
			require.Zero(t, finder.calls)
		})
	}
}

func TestPlatformAdminServer_ListOrphanedResources_ReturnsResourcesAndCountsInKindOrder(t *testing.T) {
	// Arrange
	created := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	finder := &fakeOrphanFinder{report: application.OrphanReport{
		Resources: []application.OrphanedResource{{
			Kind: "Application", Name: "app-a", Namespace: "env-e-1", ClusterID: "west",
			ProjectID: "p-1", EnvironmentID: "e-1", ProjectMissing: true, EnvironmentMissing: true, CreatedAt: created,
		}},
		Counts: application.OrphanCounts{"Environment": 0, "Application": 1, "Build": 0, "Release": 0, "ConfigRevision": 0, "Job": 0, "Database": 0, "Function": 0, "KVStore": 0, "Volume": 0, "Workspace": 0, "CustomDomain": 0},
	}}
	s := application.NewPlatformAdminServer(finder)

	// Act
	resp, err := s.ListOrphanedResources(connecttest.WithRequest(t, context.Background(), operatorRequest()))

	// Assert
	require.NoError(t, err)
	require.Len(t, resp.GetResources(), 1)
	got := resp.GetResources()[0]
	require.Equal(t, "Application", got.GetKind())
	require.Equal(t, "app-a", got.GetName())
	require.Equal(t, "env-e-1", got.GetNamespace())
	require.Equal(t, "west", got.GetClusterId())
	require.Equal(t, "p-1", got.GetProjectId())
	require.Equal(t, "e-1", got.GetEnvironmentId())
	require.True(t, got.GetProjectMissing())
	require.True(t, got.GetEnvironmentMissing())
	require.True(t, created.Equal(got.GetCreateTime().AsTime()))
	require.False(t, resp.GetTruncated())

	var kinds []string
	counts := map[string]int32{}
	for _, c := range resp.GetCounts() {
		kinds = append(kinds, c.GetKind())
		counts[c.GetKind()] = c.GetCount()
	}
	require.Equal(t, []string{"Environment", "Application", "Build", "Release", "ConfigRevision", "Job",
		"Database", "Function", "KVStore", "Volume", "Workspace", "CustomDomain"}, kinds)
	require.Equal(t, int32(1), counts["Application"])
	require.NotNil(t, resp.GetCheckTime())
}

func TestPlatformAdminServer_ListOrphanedResources_OmitsCreatedAtWhenTheResourceHasNone(t *testing.T) {
	// Arrange: a zero time must not be sent as the Unix epoch.
	finder := &fakeOrphanFinder{report: application.OrphanReport{
		Resources: []application.OrphanedResource{orphan("Build", "b-1")},
		Counts:    application.OrphanCounts{"Build": 1},
	}}

	// Act
	resp, err := application.NewPlatformAdminServer(finder).ListOrphanedResources(connecttest.WithRequest(t, context.Background(), operatorRequest()))

	// Assert
	require.NoError(t, err)
	require.Nil(t, resp.GetResources()[0].GetCreateTime())
}

func TestPlatformAdminServer_ListOrphanedResources_CapsTheListButKeepsFullCounts(t *testing.T) {
	// Arrange
	finder := &fakeOrphanFinder{report: application.OrphanReport{
		Resources: []application.OrphanedResource{orphan("Build", "b-1"), orphan("Build", "b-2"), orphan("Build", "b-3")},
		Counts:    application.OrphanCounts{"Build": 3},
	}}
	s := application.NewPlatformAdminServer(finder, application.WithMaxOrphanedResources(2))

	// Act
	resp, err := s.ListOrphanedResources(connecttest.WithRequest(t, context.Background(), operatorRequest()))

	// Assert
	require.NoError(t, err)
	require.Len(t, resp.GetResources(), 2)
	require.True(t, resp.GetTruncated())
	var build int32
	for _, c := range resp.GetCounts() {
		if c.GetKind() == "Build" {
			build = c.GetCount()
		}
	}
	require.Equal(t, int32(3), build)
}

func TestPlatformAdminServer_ListOrphanedResources_FailsInsteadOfReturningAnEmptyListWhenTheCheckFails(t *testing.T) {
	// Arrange
	finder := &fakeOrphanFinder{err: errors.New("dial tcp 10.0.0.7:8082: connection refused")}
	s := application.NewPlatformAdminServer(finder)

	// Act
	_, err := s.ListOrphanedResources(connecttest.WithRequest(t, context.Background(), operatorRequest()))

	// Assert: an outage must not read as "no orphans", and internal addresses stay in the log.
	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
	require.NotContains(t, err.Error(), "10.0.0.7")
}

func TestPlatformAdminServer_ListOrphanedResources_IsFailedPreconditionWhenTheReportIsNotConfigured(t *testing.T) {
	// Arrange: no Project Service address, so there is nothing to compare with.
	s := application.NewPlatformAdminServer(nil)

	// Act
	_, err := s.ListOrphanedResources(connecttest.WithRequest(t, context.Background(), operatorRequest()))

	// Assert
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}

func TestPlatformAdminServer_ListOrphanedResources_TruncationKeepsEveryKindThatHasOrphansVisible(t *testing.T) {
	// Arrange: a mass deletion leaves many orphaned Environments. Taking the
	// first N in kind order would hide every Application/Build behind them.
	var resources []application.OrphanedResource
	for i := range 10 {
		resources = append(resources, orphan("Environment", fmt.Sprintf("env-%d", i)))
	}
	resources = append(resources, orphan("Application", "app-1"), orphan("Build", "build-1"), orphan("Build", "build-2"))
	finder := &fakeOrphanFinder{report: application.OrphanReport{
		Resources: resources,
		Counts:    application.OrphanCounts{"Environment": 10, "Application": 1, "Build": 2},
	}}
	s := application.NewPlatformAdminServer(finder, application.WithMaxOrphanedResources(6))

	// Act
	resp, err := s.ListOrphanedResources(connecttest.WithRequest(t, context.Background(), operatorRequest()))

	// Assert: unused share of small kinds goes to the large one; 6 rows in kind order.
	require.NoError(t, err)
	require.True(t, resp.GetTruncated())
	var got []string
	for _, r := range resp.GetResources() {
		got = append(got, r.GetKind()+"/"+r.GetName())
	}
	require.Equal(t, []string{"Environment/env-0", "Environment/env-1", "Environment/env-2", "Application/app-1", "Build/build-1", "Build/build-2"}, got)
}

func TestPlatformAdminServer_ListOrphanedResources_RunsOneCheckForConcurrentCallers(t *testing.T) {
	// Arrange: every check lists every cluster, so a burst of calls must share one.
	release := make(chan struct{})
	finder := &blockingOrphanFinder{release: release}
	s := application.NewPlatformAdminServer(finder)
	const callers = 5
	errs := make(chan error, callers)

	// Act
	for range callers {
		go func() {
			_, err := s.ListOrphanedResources(connecttest.WithRequest(t, context.Background(), operatorRequest()))
			errs <- err
		}()
	}
	require.Eventually(t, func() bool { return finder.started.Load() >= 1 }, time.Second, time.Millisecond)
	time.Sleep(50 * time.Millisecond) // let the other callers join the in-flight check
	close(release)

	// Assert
	for range callers {
		require.NoError(t, <-errs)
	}
	require.EqualValues(t, 1, finder.started.Load())
}

func TestPlatformAdminServer_ListOrphanedResources_StopsWaitingWhenTheCallerCancels(t *testing.T) {
	// Arrange: the check never finishes.
	s := application.NewPlatformAdminServer(&blockingOrphanFinder{release: make(chan struct{})})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)

	// Act
	go func() {
		_, err := s.ListOrphanedResources(connecttest.WithRequest(t, ctx, operatorRequest()))
		done <- err
	}()
	cancel()

	// Assert
	select {
	case err := <-done:
		require.Error(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("ListOrphanedResources kept waiting after its caller cancelled")
	}
}

type blockingOrphanFinder struct {
	release chan struct{}
	started atomic.Int32
}

func (f *blockingOrphanFinder) Find(ctx context.Context) (application.OrphanReport, error) {
	f.started.Add(1)
	select {
	case <-f.release:
		return application.OrphanReport{Counts: application.OrphanCounts{}}, nil
	case <-ctx.Done():
		return application.OrphanReport{}, ctx.Err()
	}
}

type panickingOrphanFinder struct{ calls atomic.Int32 }

func (f *panickingOrphanFinder) Find(context.Context) (application.OrphanReport, error) {
	if f.calls.Add(1) == 1 {
		panic("nil cluster client")
	}
	return application.OrphanReport{Counts: application.OrphanCounts{}}, nil
}

func TestPlatformAdminServer_ListOrphanedResources_SurvivesAPanicInTheCheckAndRecovers(t *testing.T) {
	// Arrange: the check runs in its own goroutine, outside the handler's panic
	// recovery, so a panic there would take down the whole application-admin.
	finder := &panickingOrphanFinder{}
	s := application.NewPlatformAdminServer(finder)

	// Act
	_, firstErr := s.ListOrphanedResources(connecttest.WithRequest(t, context.Background(), operatorRequest()))
	_, secondErr := s.ListOrphanedResources(connecttest.WithRequest(t, context.Background(), operatorRequest()))

	// Assert: the first call fails cleanly and does not wedge later ones.
	require.Equal(t, connect.CodeInternal, connect.CodeOf(firstErr))
	require.NoError(t, secondErr)
}

func TestPlatformAdminServer_ListOrphanedResources_ReportsWhenTheCheckStartedNotWhenTheResponseWasBuilt(t *testing.T) {
	// Arrange: a caller that waits on a slow check must not be told the data is as fresh as "now".
	release := make(chan struct{})
	s := application.NewPlatformAdminServer(&blockingOrphanFinder{release: release})
	type result struct {
		resp *applicationv1.ListOrphanedResourcesResponse
		err  error
	}
	done := make(chan result, 1)

	// Act
	go func() {
		resp, err := s.ListOrphanedResources(connecttest.WithRequest(t, context.Background(), operatorRequest()))
		done <- result{resp, err}
	}()
	time.Sleep(100 * time.Millisecond)
	releasedAt := time.Now()
	close(release)
	got := <-done

	// Assert
	require.NoError(t, got.err)
	require.True(t, got.resp.GetCheckTime().AsTime().Before(releasedAt), "checked_at must be when the check began")
}

func TestPlatformAdminServer_ListOrphanedResources_TreatsANonPositiveCapAsTheDefault(t *testing.T) {
	// Arrange: a bad config value must not panic at request time.
	finder := &fakeOrphanFinder{report: application.OrphanReport{
		Resources: []application.OrphanedResource{orphan("Build", "b-1"), orphan("Build", "b-2")},
		Counts:    application.OrphanCounts{"Build": 2},
	}}
	s := application.NewPlatformAdminServer(finder, application.WithMaxOrphanedResources(-1))

	// Act
	resp, err := s.ListOrphanedResources(connecttest.WithRequest(t, context.Background(), operatorRequest()))

	// Assert
	require.NoError(t, err)
	require.Len(t, resp.GetResources(), 2)
}

func TestPlatformAdminServer_ListOrphanedResources_NamesTheClustersItCouldNotReach(t *testing.T) {
	// Arrange
	finder := &fakeOrphanFinder{report: application.OrphanReport{
		Counts:              application.OrphanCounts{"Application": 0},
		UnreachableClusters: []string{"wl2"},
	}}
	s := application.NewPlatformAdminServer(finder)

	// Act
	resp, err := s.ListOrphanedResources(connecttest.WithRequest(t, context.Background(), operatorRequest()))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"wl2"}, resp.GetUnreachableClusterIds())
}
