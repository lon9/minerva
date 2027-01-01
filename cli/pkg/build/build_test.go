package build_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

type fakeBuildServer struct {
	buildv1.UnimplementedBuildServiceServer

	triggered *buildv1.TriggerBuildRequest
	listed    *buildv1.ListBuildsRequest
	build     *buildv1.Build
	getErr    error

	cancelReq *buildv1.CancelBuildRequest

	logsReq *buildv1.GetBuildLogsRequest
	logs    []byte
	logsErr error

	followReq *buildv1.FollowBuildLogsRequest
	pieces    []string
}

func (f *fakeBuildServer) FollowBuildLogs(req *buildv1.FollowBuildLogsRequest, stream buildv1.BuildService_FollowBuildLogsServer) error {
	f.followReq = req
	if f.logsErr != nil {
		return f.logsErr
	}
	for _, p := range f.pieces {
		if err := stream.Send(&buildv1.FollowBuildLogsResponse{Content: p}); err != nil {
			return err
		}
	}
	return nil
}

func (f *fakeBuildServer) GetBuildLogs(_ context.Context, req *buildv1.GetBuildLogsRequest) (*buildv1.GetBuildLogsResponse, error) {
	f.logsReq = req
	if f.logsErr != nil {
		return nil, f.logsErr
	}
	return &buildv1.GetBuildLogsResponse{Content: string(f.logs)}, nil
}

func (f *fakeBuildServer) CancelBuild(_ context.Context, req *buildv1.CancelBuildRequest) (*buildv1.Build, error) {
	f.cancelReq = req
	return &buildv1.Build{BuildId: req.GetBuildId(), Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Running"}}, nil
}

func (f *fakeBuildServer) TriggerBuild(_ context.Context, req *buildv1.TriggerBuildRequest) (*buildv1.Build, error) {
	f.triggered = req
	return &buildv1.Build{BuildId: "build-1", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Pending"}}, nil
}

func (f *fakeBuildServer) GetBuild(context.Context, *buildv1.GetBuildRequest) (*buildv1.Build, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.build, nil
}

func (f *fakeBuildServer) ListBuilds(_ context.Context, req *buildv1.ListBuildsRequest) (*buildv1.ListBuildsResponse, error) {
	f.listed = req
	return &buildv1.ListBuildsResponse{Builds: []*buildv1.Build{{BuildId: "build-1", ApplicationId: "app-1", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Running"}}}}, nil
}

func TestBuildsTrigger_GitSourceSendsRequest(t *testing.T) {
	// Arrange
	fake := &fakeBuildServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execBuildCommand(t, f, stdout, "builds", "trigger", "--project", "p-1", "--environment", "env-1",
		"--application", "app-1", "--git-url", "https://example.com/r.git", "--git-ref", "main", "--git-context-dir", "services/api", "--git-dockerfile", "deploy/Dockerfile", "--builder", "buildkit", "--timeout", "600")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	got := fake.triggered
	if got == nil || got.ProjectId != "p-1" || got.EnvironmentId != "env-1" || got.ApplicationId != "app-1" {
		t.Fatalf("TriggerBuild got %+v", got)
	}
	if git := got.GetSource().GetGit(); git.GetUrl() != "https://example.com/r.git" || git.GetRef() != "main" || git.GetContextDir() != "services/api" || git.GetDockerfilePath() != "deploy/Dockerfile" {
		t.Errorf("source = %+v", got.Source)
	}
	if got.Builder != buildv1.Builder_BUILDER_BUILDKIT || got.TimeoutSeconds != 600 {
		t.Errorf("builder/timeout = %v/%d", got.Builder, got.TimeoutSeconds)
	}
	if !strings.Contains(stdout.String(), "build-1") {
		t.Errorf("output = %q, want the new build's id", stdout.String())
	}
}

func TestBuildsTrigger_ExistingImageNeedsNoBuilder(t *testing.T) {
	// Arrange
	fake := &fakeBuildServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execBuildCommand(t, f, stdout, "builds", "trigger", "--project", "p-1", "--environment", "env-1",
		"--repository", "web", "--existing-image", "registry.example.com/web@sha256:abc")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.triggered.GetSource().GetExistingImage() != "registry.example.com/web@sha256:abc" || fake.triggered.DestinationRepository != "web" {
		t.Errorf("TriggerBuild got %+v", fake.triggered)
	}
	if fake.triggered.Builder != buildv1.Builder_BUILDER_UNSPECIFIED {
		t.Errorf("Builder = %v, want UNSPECIFIED", fake.triggered.Builder)
	}
}

func TestBuildsTrigger_TarballSourceSendsObjectRef(t *testing.T) {
	// Arrange
	fake := &fakeBuildServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execBuildCommand(t, f, stdout, "builds", "trigger", "--project", "p-1", "--environment", "env-1",
		"--tarball", "bucket-1/src.tgz", "--builder", "buildkit")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.triggered.GetSource().GetTarballObjectRef() != "bucket-1/src.tgz" || fake.triggered.Builder != buildv1.Builder_BUILDER_BUILDKIT {
		t.Errorf("TriggerBuild got %+v", fake.triggered)
	}
}

func TestBuildsTrigger_RejectsAmbiguousOrMissingSourceWithoutCallingServer(t *testing.T) {
	for name, args := range map[string][]string{
		"no source":   {"--builder", "buildkit"},
		"two sources": {"--git-url", "https://example.com/r.git", "--tarball", "b/o", "--builder", "buildkit"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			fake := &fakeBuildServer{}
			f, stdout := newTestFactory(t, fake)

			// Act
			err := execBuildCommand(t, f, stdout, append([]string{"builds", "trigger", "--project", "p-1", "--environment", "env-1"}, args...)...)

			// Assert
			if err == nil {
				t.Fatal("expected an error")
			}
			if fake.triggered != nil {
				t.Errorf("server was called with %+v, want no call", fake.triggered)
			}
		})
	}
}

func TestBuildsTrigger_RejectsUnknownBuilder(t *testing.T) {
	// Arrange
	fake := &fakeBuildServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execBuildCommand(t, f, stdout, "builds", "trigger", "--project", "p-1", "--environment", "env-1",
		"--git-url", "https://example.com/r.git", "--builder", "docker")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "docker") {
		t.Fatalf("err = %v, want an error naming the bad builder", err)
	}
	if fake.triggered != nil {
		t.Error("server was called, want no call")
	}
}

func TestBuildsGet_PrintsStatusAndImageRef(t *testing.T) {
	// Arrange
	fake := &fakeBuildServer{build: &buildv1.Build{
		BuildId: "build-1", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Succeeded"}, ImageRef: "reg/p/web@sha256:abc",
	}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execBuildCommand(t, f, stdout, "builds", "get", "build-1", "--project", "p-1", "--environment", "env-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	for _, want := range []string{"STATUS", "Available", "Succeeded", "reg/p/web@sha256:abc"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output = %q, want it to contain %q", stdout.String(), want)
		}
	}
}

func TestBuildsGet_PropagatesError(t *testing.T) {
	// Arrange
	fake := &fakeBuildServer{getErr: status.Error(codes.NotFound, "no such build")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execBuildCommand(t, f, stdout, "builds", "get", "missing", "--project", "p-1", "--environment", "env-1")

	// Assert
	if err == nil {
		t.Fatal("expected an error")
	}
}

func TestBuildsList_FiltersByApplication(t *testing.T) {
	// Arrange
	fake := &fakeBuildServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execBuildCommand(t, f, stdout, "builds", "list", "--project", "p-1", "--environment", "env-1", "--application", "app-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.listed.ApplicationId != "app-1" {
		t.Errorf("ListBuilds got %+v", fake.listed)
	}
	if !strings.Contains(stdout.String(), "build-1") || !strings.Contains(stdout.String(), "Running") {
		t.Errorf("output = %q", stdout.String())
	}
}

func TestBuildsLogs_PrintsTheArchivedLogVerbatim(t *testing.T) {
	// Arrange
	fake := &fakeBuildServer{logs: []byte("==> build <==\nstep 1\n")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execBuildCommand(t, f, stdout, "builds", "logs", "build-1", "--project", "p-1", "--environment", "env-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if stdout.String() != "==> build <==\nstep 1\n" {
		t.Errorf("output = %q, want the log verbatim", stdout.String())
	}
	if fake.logsReq.GetProjectId() != "p-1" || fake.logsReq.GetEnvironmentId() != "env-1" || fake.logsReq.GetBuildId() != "build-1" {
		t.Errorf("request = %+v", fake.logsReq)
	}
}

func TestBuildsLogs_PropagatesError(t *testing.T) {
	fake := &fakeBuildServer{logsErr: status.Error(codes.FailedPrecondition, "not archived")}
	f, stdout := newTestFactory(t, fake)

	err := execBuildCommand(t, f, stdout, "builds", "logs", "build-1", "--project", "p-1", "--environment", "env-1")

	if err == nil {
		t.Fatal("expected an error")
	}
}

func TestBuildsTrigger_WaitReturnsWhenTheBuildSucceeds(t *testing.T) {
	// Arrange
	fake := &fakeBuildServer{build: &buildv1.Build{BuildId: "build-1", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Succeeded"}, ImageRef: "reg/app@sha256:1"}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execBuildCommand(t, f, stdout, "builds", "trigger", "--project", "p-1", "--environment", "env-1",
		"--existing-image", "reg/app:1", "--wait")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if !strings.Contains(stdout.String(), "Build build-1 succeeded") {
		t.Errorf("output lacks the success line:\n%s", stdout.String())
	}
}

func TestBuildsTrigger_WaitFailsWhenTheBuildFails(t *testing.T) {
	// Arrange
	fake := &fakeBuildServer{build: &buildv1.Build{BuildId: "build-1", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, Reason: "Failed"}}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execBuildCommand(t, f, stdout, "builds", "trigger", "--project", "p-1", "--environment", "env-1",
		"--existing-image", "reg/app:1", "--wait")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "build-1") || !strings.Contains(err.Error(), "Failed") {
		t.Errorf("err = %v, want a failure naming the build", err)
	}
}

func TestBuilds_ResolveApplicationName(t *testing.T) {
	tests := []struct {
		name string
		args []string
		got  func(*fakeBuildServer) string
	}{
		{"trigger", []string{"builds", "trigger", "--existing-image", "r/i:1"}, func(f *fakeBuildServer) string { return f.triggered.GetApplicationId() }},
		{"list", []string{"builds", "list"}, func(f *fakeBuildServer) string { return f.listed.GetApplicationId() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			fake := &fakeBuildServer{}
			f, stdout := newTestFactory(t, fake)
			args := append(tt.args, "--project", "p-1", "--environment", "env-1", "--application", "web")

			// Act
			err := execBuildCommand(t, f, stdout, args...)

			// Assert
			if err != nil {
				t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
			}
			if got := tt.got(fake); got != "app-1" {
				t.Errorf("ApplicationId = %q, want app-1", got)
			}
		})
	}
}

func TestBuildsCancel_SendsTheBuildAndSaysItWasRequested(t *testing.T) {
	// Arrange
	fake := &fakeBuildServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execBuildCommand(t, f, stdout, "builds", "cancel", "build-1", "--project", "p-1", "--environment", "env-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.cancelReq.GetBuildId() != "build-1" || fake.cancelReq.GetProjectId() != "p-1" || fake.cancelReq.GetEnvironmentId() != "env-1" {
		t.Errorf("request = %+v", fake.cancelReq)
	}
	if !strings.Contains(stdout.String(), "build-1") {
		t.Errorf("output = %q, want it to name the Build", stdout.String())
	}
}

func TestBuildsLogs_FollowPrintsEachPieceAsItArrives(t *testing.T) {
	// Arrange
	fake := &fakeBuildServer{pieces: []string{"==> build <==\n", "step 1\n", "step 2\n"}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execBuildCommand(t, f, stdout, "builds", "logs", "build-1", "--follow", "--project", "p-1", "--environment", "env-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if stdout.String() != "==> build <==\nstep 1\nstep 2\n" {
		t.Errorf("output = %q", stdout.String())
	}
	if fake.followReq.GetBuildId() != "build-1" || fake.followReq.GetProjectId() != "p-1" || fake.followReq.GetEnvironmentId() != "env-1" {
		t.Errorf("request = %+v", fake.followReq)
	}
	if fake.logsReq != nil {
		t.Error("--follow must not call the unary GetBuildLogs")
	}
}

func TestBuildsLogs_FollowPropagatesError(t *testing.T) {
	fake := &fakeBuildServer{logsErr: status.Error(codes.FailedPrecondition, "not available")}
	f, stdout := newTestFactory(t, fake)

	err := execBuildCommand(t, f, stdout, "builds", "logs", "build-1", "--follow", "--project", "p-1", "--environment", "env-1")

	if err == nil {
		t.Fatal("expected an error")
	}
}

func TestBuildsTrigger_SendsTheRequestID(t *testing.T) {
	fake := &fakeBuildServer{}
	f, stdout := newTestFactory(t, fake)

	err := execBuildCommand(t, f, stdout, "builds", "trigger", "--project", "p-1", "--environment", "env-1",
		"--repository", "web", "--existing-image", "registry.example.com/web@sha256:abc", "--request-id", "req-7")

	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.triggered.GetRequestId() != "req-7" {
		t.Errorf("request_id = %q, want req-7", fake.triggered.GetRequestId())
	}
}
