package build_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

type mockBuildServer struct {
	buildv1.UnimplementedBuildServiceServer
	triggerBuild func(context.Context, *buildv1.TriggerBuildRequest) (*buildv1.Build, error)
	getBuild     func(context.Context, *buildv1.GetBuildRequest) (*buildv1.Build, error)
	listBuilds   func(context.Context, *buildv1.ListBuildsRequest) (*buildv1.ListBuildsResponse, error)
	getBuildLogs func(context.Context, *buildv1.GetBuildLogsRequest) (*buildv1.GetBuildLogsResponse, error)
	cancelBuild  func(context.Context, *buildv1.CancelBuildRequest) (*buildv1.Build, error)
	followLogs   func(*buildv1.FollowBuildLogsRequest, buildv1.BuildService_FollowBuildLogsServer) error
}

func (m *mockBuildServer) FollowBuildLogs(req *buildv1.FollowBuildLogsRequest, stream buildv1.BuildService_FollowBuildLogsServer) error {
	return m.followLogs(req, stream)
}

func (m *mockBuildServer) CancelBuild(ctx context.Context, req *buildv1.CancelBuildRequest) (*buildv1.Build, error) {
	return m.cancelBuild(ctx, req)
}

func (m *mockBuildServer) GetBuildLogs(ctx context.Context, req *buildv1.GetBuildLogsRequest) (*buildv1.GetBuildLogsResponse, error) {
	return m.getBuildLogs(ctx, req)
}

func (m *mockBuildServer) TriggerBuild(ctx context.Context, req *buildv1.TriggerBuildRequest) (*buildv1.Build, error) {
	return m.triggerBuild(ctx, req)
}

func (m *mockBuildServer) GetBuild(ctx context.Context, req *buildv1.GetBuildRequest) (*buildv1.Build, error) {
	return m.getBuild(ctx, req)
}

func (m *mockBuildServer) ListBuilds(ctx context.Context, req *buildv1.ListBuildsRequest) (*buildv1.ListBuildsResponse, error) {
	return m.listBuilds(ctx, req)
}

func TestTriggerBuild_SendsRequestAndReturnsBuild(t *testing.T) {
	// Arrange
	var gotReq *buildv1.TriggerBuildRequest
	mock := &mockBuildServer{
		triggerBuild: func(_ context.Context, req *buildv1.TriggerBuildRequest) (*buildv1.Build, error) {
			gotReq = req
			return &buildv1.Build{BuildId: "b-1", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Pending"}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	b, err := client.TriggerBuild(context.Background(), &buildv1.TriggerBuildRequest{
		ProjectId: "p-1", EnvironmentId: "env-1", ApplicationId: "app-1",
		Builder: buildv1.Builder_BUILDER_BUILDKIT,
	})

	// Assert
	if err != nil {
		t.Fatalf("TriggerBuild: %v", err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.EnvironmentId != "env-1" || gotReq.Builder != buildv1.Builder_BUILDER_BUILDKIT {
		t.Errorf("request = %+v", gotReq)
	}
	if b.BuildId != "b-1" {
		t.Errorf("BuildId = %q, want b-1", b.BuildId)
	}
}

func TestGetBuild_SendsIdentifiersAndPropagatesNotFound(t *testing.T) {
	// Arrange
	var gotReq *buildv1.GetBuildRequest
	mock := &mockBuildServer{
		getBuild: func(_ context.Context, req *buildv1.GetBuildRequest) (*buildv1.Build, error) {
			gotReq = req
			return nil, status.Error(codes.NotFound, "no such build")
		},
	}
	client := newTestClient(t, mock)

	// Act
	_, err := client.GetBuild(context.Background(), "p-1", "env-1", "b-1")

	// Assert
	if status.Code(err) != codes.NotFound {
		t.Fatalf("code = %v, want NotFound (err=%v)", status.Code(err), err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.EnvironmentId != "env-1" || gotReq.BuildId != "b-1" {
		t.Errorf("request = %+v", gotReq)
	}
}

func TestListBuilds_FollowsPageTokensAndFiltersByApplication(t *testing.T) {
	// Arrange
	var gotApps []string
	mock := &mockBuildServer{
		listBuilds: func(_ context.Context, req *buildv1.ListBuildsRequest) (*buildv1.ListBuildsResponse, error) {
			gotApps = append(gotApps, req.ApplicationId)
			if req.PageToken == "" {
				return &buildv1.ListBuildsResponse{Builds: []*buildv1.Build{{BuildId: "b-1"}}, NextPageToken: "next"}, nil
			}
			return &buildv1.ListBuildsResponse{Builds: []*buildv1.Build{{BuildId: "b-2"}}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	var ids []string
	for b, err := range client.ListBuilds(context.Background(), "p-1", "env-1", "app-1") {
		if err != nil {
			t.Fatalf("ListBuilds: %v", err)
		}
		ids = append(ids, b.BuildId)
	}

	// Assert
	if len(ids) != 2 || ids[0] != "b-1" || ids[1] != "b-2" {
		t.Errorf("ids = %v, want [b-1 b-2]", ids)
	}
	for _, a := range gotApps {
		if a != "app-1" {
			t.Errorf("application filter = %q on a page, want app-1", a)
		}
	}
}

func TestGetBuildLogs_SendsScopeAndReturnsContent(t *testing.T) {
	// Arrange
	var gotReq *buildv1.GetBuildLogsRequest
	mock := &mockBuildServer{
		getBuildLogs: func(_ context.Context, req *buildv1.GetBuildLogsRequest) (*buildv1.GetBuildLogsResponse, error) {
			gotReq = req
			return &buildv1.GetBuildLogsResponse{Content: "==> build <==\nok\n"}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	logs, err := client.GetBuildLogs(context.Background(), "p-1", "env-1", "b-1")

	// Assert
	if err != nil {
		t.Fatalf("GetBuildLogs: %v", err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.EnvironmentId != "env-1" || gotReq.BuildId != "b-1" {
		t.Errorf("request = %+v", gotReq)
	}
	if string(logs) != "==> build <==\nok\n" {
		t.Errorf("logs = %q", logs)
	}
}

func TestGetBuildLogs_PropagatesError(t *testing.T) {
	mock := &mockBuildServer{
		getBuildLogs: func(context.Context, *buildv1.GetBuildLogsRequest) (*buildv1.GetBuildLogsResponse, error) {
			return nil, status.Error(codes.FailedPrecondition, "not archived")
		},
	}
	client := newTestClient(t, mock)

	_, err := client.GetBuildLogs(context.Background(), "p-1", "env-1", "b-1")

	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("code = %v, want FailedPrecondition", status.Code(err))
	}
}

func TestCancelBuild_SendsIdentifiersAndReturnsTheBuild(t *testing.T) {
	// Arrange
	var gotReq *buildv1.CancelBuildRequest
	mock := &mockBuildServer{
		cancelBuild: func(_ context.Context, req *buildv1.CancelBuildRequest) (*buildv1.Build, error) {
			gotReq = req
			return &buildv1.Build{BuildId: "b-1"}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	b, err := client.CancelBuild(context.Background(), "p-1", "env-1", "b-1")

	// Assert
	if err != nil {
		t.Fatalf("CancelBuild: %v", err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.EnvironmentId != "env-1" || gotReq.BuildId != "b-1" || b.BuildId != "b-1" {
		t.Errorf("request = %+v, build = %+v", gotReq, b)
	}
}

func TestFollowBuildLogs_YieldsEachPieceAndEndsWhenTheStreamCloses(t *testing.T) {
	// Arrange
	var gotReq *buildv1.FollowBuildLogsRequest
	mock := &mockBuildServer{
		followLogs: func(req *buildv1.FollowBuildLogsRequest, stream buildv1.BuildService_FollowBuildLogsServer) error {
			gotReq = req
			for _, piece := range []string{"==> build <==\n", "step 1\n"} {
				if err := stream.Send(&buildv1.FollowBuildLogsResponse{Content: piece}); err != nil {
					return err
				}
			}
			return nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	var got []string
	for piece, err := range client.FollowBuildLogs(context.Background(), "p-1", "env-1", "b-1") {
		if err != nil {
			t.Fatalf("FollowBuildLogs: %v", err)
		}
		got = append(got, piece)
	}

	// Assert
	if gotReq.ProjectId != "p-1" || gotReq.EnvironmentId != "env-1" || gotReq.BuildId != "b-1" {
		t.Errorf("request = %+v", gotReq)
	}
	if len(got) != 2 || got[0] != "==> build <==\n" || got[1] != "step 1\n" {
		t.Errorf("pieces = %q", got)
	}
}

func TestFollowBuildLogs_YieldsTheServerError(t *testing.T) {
	mock := &mockBuildServer{
		followLogs: func(*buildv1.FollowBuildLogsRequest, buildv1.BuildService_FollowBuildLogsServer) error {
			return status.Error(codes.FailedPrecondition, "not available")
		},
	}
	client := newTestClient(t, mock)

	var gotErr error
	for _, err := range client.FollowBuildLogs(context.Background(), "p-1", "env-1", "b-1") {
		gotErr = err
	}

	if status.Code(gotErr) != codes.FailedPrecondition {
		t.Errorf("err = %v, want FailedPrecondition", gotErr)
	}
}

// The server ends a follow with the token that opened it; the next one replays the log from the
// start, so what was already received is skipped.
func TestFollowBuildLogs_ResumesWhereAStreamCutByTheServerStopped(t *testing.T) {
	// Arrange
	streams := 0
	client := newTestClient(t, &mockBuildServer{followLogs: func(_ *buildv1.FollowBuildLogsRequest, stream buildv1.BuildService_FollowBuildLogsServer) error {
		streams++
		if streams == 1 {
			if err := stream.Send(&buildv1.FollowBuildLogsResponse{Content: "one\n"}); err != nil {
				return err
			}
			return status.Error(codes.DeadlineExceeded, "follow again")
		}
		return stream.Send(&buildv1.FollowBuildLogsResponse{Content: "one\ntwo\n"})
	}})

	// Act
	var got string
	for piece, err := range client.FollowBuildLogs(context.Background(), "p-1", "env-1", "b-1") {
		if err != nil {
			t.Fatalf("FollowBuildLogs: %v", err)
		}
		got += piece
	}

	// Assert
	if got != "one\ntwo\n" || streams != 2 {
		t.Errorf("got %q over %d streams, want each line once over 2", got, streams)
	}
}

func TestFollowBuildLogs_GivesUpWhenStreamsKeepEndingWithNothing(t *testing.T) {
	// Arrange
	streams := 0
	client := newTestClient(t, &mockBuildServer{followLogs: func(*buildv1.FollowBuildLogsRequest, buildv1.BuildService_FollowBuildLogsServer) error {
		streams++
		return status.Error(codes.DeadlineExceeded, "follow again")
	}})

	// Act
	var got error
	for _, err := range client.FollowBuildLogs(context.Background(), "p-1", "env-1", "b-1") {
		got = err
	}

	// Assert
	if status.Code(got) != codes.DeadlineExceeded || streams != 3 {
		t.Errorf("err = %v after %d streams, want DeadlineExceeded after 3", got, streams)
	}
}
