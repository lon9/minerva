package project_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/project"
)

type fakeDeletionSummaryLister struct {
	rows []projectrepo.DeletionSummary
	next string
	err  error

	gotStates []projectrepo.ProjectState
	gotSize   int
	gotToken  string
}

func (f *fakeDeletionSummaryLister) ListDeletions(_ context.Context, states []projectrepo.ProjectState, pageSize int, pageToken string) ([]projectrepo.DeletionSummary, string, error) {
	f.gotStates, f.gotSize, f.gotToken = states, pageSize, pageToken
	return f.rows, f.next, f.err
}

func newDeletionListServer(t *testing.T, lister *fakeDeletionSummaryLister) *project.PlatformServer {
	t.Helper()
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{},
		project.WithDeletionSummaryReader(lister))
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	return srv
}

func listDeletionsRequest(msg *projectv1.ListProjectDeletionsRequest, headers map[string]string) *projectv1.ListProjectDeletionsRequest {
	return withHeaders(msg, headers)
}

func TestPlatformServer_ListProjectDeletions_ReturnsSummariesWithTaskCountsAndNextPage(t *testing.T) {
	// Arrange
	requestedAt := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	lister := &fakeDeletionSummaryLister{
		rows: []projectrepo.DeletionSummary{{
			ID: testProjectUUID, Name: "app", State: projectrepo.StateDeleting, DeleteRequestedAt: &requestedAt,
			Counts: projectrepo.TaskCounts{Pending: 1, InProgress: 2, Done: 3, Failed: 4, Skipped: 5},
		}},
		next: "cursor-2",
	}
	srv := newDeletionListServer(t, lister)

	// Act
	resp, err := srv.ListProjectDeletions(connecttest.WithRequest(t, context.Background(), listDeletionsRequest(&projectv1.ListProjectDeletionsRequest{}, operatorHeaders())))

	// Assert
	if err != nil {
		t.Fatalf("ListProjectDeletions: %v", err)
	}
	if resp.GetNextPageToken() != "cursor-2" || len(resp.GetDeletions()) != 1 {
		t.Fatalf("response = %v", resp)
	}
	d := resp.GetDeletions()[0]
	if d.GetProjectId() != testProjectUUID || d.GetName() != "app" || d.GetState() != projectv1.ProjectState_PROJECT_STATE_DELETING {
		t.Errorf("summary = %v", d)
	}
	if !d.GetDeleteRequestTime().AsTime().Equal(requestedAt) ||
		!d.GetGracePeriodExpireTime().AsTime().Equal(requestedAt.Add(project.DeletionGracePeriod)) {
		t.Errorf("times = %v / %v", d.GetDeleteRequestTime(), d.GetGracePeriodExpireTime())
	}
	c := d.GetTaskCounts()
	if c.GetPending() != 1 || c.GetInProgress() != 2 || c.GetDone() != 3 || c.GetFailed() != 4 || c.GetSkipped() != 5 {
		t.Errorf("task_counts = %v", c)
	}
}

func TestPlatformServer_ListProjectDeletions_DefaultsToEveryDeletionState(t *testing.T) {
	// Arrange
	lister := &fakeDeletionSummaryLister{}
	srv := newDeletionListServer(t, lister)

	// Act
	_, err := srv.ListProjectDeletions(connecttest.WithRequest(t, context.Background(), listDeletionsRequest(&projectv1.ListProjectDeletionsRequest{PageToken: "tok"}, operatorHeaders())))

	// Assert
	if err != nil {
		t.Fatalf("ListProjectDeletions: %v", err)
	}
	want := []projectrepo.ProjectState{projectrepo.StateDeleteRequested, projectrepo.StateDeleting, projectrepo.StateDeleted}
	if len(lister.gotStates) != len(want) {
		t.Fatalf("states = %v, want %v", lister.gotStates, want)
	}
	for i := range want {
		if lister.gotStates[i] != want[i] {
			t.Fatalf("states = %v, want %v", lister.gotStates, want)
		}
	}
	if lister.gotToken != "tok" {
		t.Errorf("page token = %q, want it passed through", lister.gotToken)
	}
}

func TestPlatformServer_ListProjectDeletions_PassesTheStateFilterThrough(t *testing.T) {
	// Arrange
	lister := &fakeDeletionSummaryLister{}
	srv := newDeletionListServer(t, lister)
	req := listDeletionsRequest(&projectv1.ListProjectDeletionsRequest{
		StateFilter: []projectv1.ProjectState{projectv1.ProjectState_PROJECT_STATE_DELETING},
	}, operatorHeaders())

	// Act
	_, err := srv.ListProjectDeletions(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("ListProjectDeletions: %v", err)
	}
	if len(lister.gotStates) != 1 || lister.gotStates[0] != projectrepo.StateDeleting {
		t.Fatalf("states = %v, want [DELETING]", lister.gotStates)
	}
}

func TestPlatformServer_ListProjectDeletions_ClampsThePageSize(t *testing.T) {
	tests := []struct {
		name string
		in   int32
		want int
	}{
		{"unset falls back to the default", 0, 50},
		{"negative falls back to the default", -3, 50},
		{"within range is kept", 10, 10},
		{"above the cap is clamped", 100_000, 200},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			lister := &fakeDeletionSummaryLister{}
			srv := newDeletionListServer(t, lister)

			// Act
			_, err := srv.ListProjectDeletions(connecttest.WithRequest(t, context.Background(), listDeletionsRequest(&projectv1.ListProjectDeletionsRequest{PageSize: tc.in}, operatorHeaders())))

			// Assert
			if err != nil {
				t.Fatalf("ListProjectDeletions: %v", err)
			}
			if lister.gotSize != tc.want {
				t.Fatalf("page size = %d, want %d", lister.gotSize, tc.want)
			}
		})
	}
}

func TestPlatformServer_ListProjectDeletions_Guards(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		filter  []projectv1.ProjectState
		want    connect.Code
	}{
		{"non-operator is denied", map[string]string{forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "u-1"}, nil, connect.CodePermissionDenied},
		{"ACTIVE is not a deletion state", operatorHeaders(), []projectv1.ProjectState{projectv1.ProjectState_PROJECT_STATE_ACTIVE}, connect.CodeInvalidArgument},
		{"UNSPECIFIED is rejected", operatorHeaders(), []projectv1.ProjectState{projectv1.ProjectState_PROJECT_STATE_UNSPECIFIED}, connect.CodeInvalidArgument},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			lister := &fakeDeletionSummaryLister{}
			srv := newDeletionListServer(t, lister)

			// Act
			_, err := srv.ListProjectDeletions(connecttest.WithRequest(t, context.Background(), listDeletionsRequest(&projectv1.ListProjectDeletionsRequest{StateFilter: tc.filter}, tc.headers)))

			// Assert
			if connect.CodeOf(err) != tc.want {
				t.Fatalf("code = %v (err %v), want %v", connect.CodeOf(err), err, tc.want)
			}
			if lister.gotStates != nil {
				t.Errorf("the repository was queried despite the rejection")
			}
		})
	}
}

func TestPlatformServer_ListProjectDeletions_UnimplementedWithoutSummaryReader(t *testing.T) {
	// Arrange
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}

	// Act
	_, err = srv.ListProjectDeletions(connecttest.WithRequest(t, context.Background(), listDeletionsRequest(&projectv1.ListProjectDeletionsRequest{}, operatorHeaders())))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("code = %v, want Unimplemented", connect.CodeOf(err))
	}
}

func TestPlatformServer_ListProjectDeletions_HidesInternalErrors(t *testing.T) {
	// Arrange
	srv := newDeletionListServer(t, &fakeDeletionSummaryLister{err: errors.New("secret-db-detail")})

	// Act
	_, err := srv.ListProjectDeletions(connecttest.WithRequest(t, context.Background(), listDeletionsRequest(&projectv1.ListProjectDeletionsRequest{}, operatorHeaders())))

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal", connect.CodeOf(err))
	}
	if err != nil && strings.Contains(err.Error(), "secret-db-detail") {
		t.Errorf("error leaks internals: %v", err)
	}
}

func TestPlatformServer_ListProjectDeletions_RejectsAMalformedPageToken(t *testing.T) {
	// Arrange
	srv := newDeletionListServer(t, &fakeDeletionSummaryLister{err: projectrepo.ErrInvalidPageToken})

	// Act
	_, err := srv.ListProjectDeletions(connecttest.WithRequest(t, context.Background(), listDeletionsRequest(&projectv1.ListProjectDeletionsRequest{PageToken: "garbage"}, operatorHeaders())))

	// Assert
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}
