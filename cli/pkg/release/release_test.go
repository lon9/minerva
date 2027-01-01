package release_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/cli/pkg/clitest"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	releasev1 "github.com/lon9/minerva/proto/paas/release/v1"
)

type fakeApplicationServer struct {
	applicationv1.UnimplementedApplicationServiceServer

	app    *applicationv1.Application
	getErr error
	got    *applicationv1.GetApplicationRequest
}

func (f *fakeApplicationServer) ListApplications(context.Context, *applicationv1.ListApplicationsRequest) (*applicationv1.ListApplicationsResponse, error) {
	return &applicationv1.ListApplicationsResponse{Applications: []*applicationv1.Application{{ApplicationId: "app-1", Name: "web"}}}, nil
}

func (f *fakeApplicationServer) GetApplication(_ context.Context, req *applicationv1.GetApplicationRequest) (*applicationv1.Application, error) {
	f.got = req
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.app, nil
}

type fakeReleaseServer struct {
	releasev1.UnimplementedReleaseServiceServer

	created    *releasev1.CreateReleaseRequest
	listed     *releasev1.ListReleasesRequest
	promoted   *releasev1.PromoteReleaseRequest
	rolledBack *releasev1.RollbackReleaseRequest
	release    *releasev1.Release
	getErr     error
}

func (f *fakeReleaseServer) CreateRelease(_ context.Context, req *releasev1.CreateReleaseRequest) (*releasev1.Release, error) {
	f.created = req
	return &releasev1.Release{ReleaseId: "rel-1", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "AwaitingPromotion"}}, nil
}

func (f *fakeReleaseServer) GetRelease(context.Context, *releasev1.GetReleaseRequest) (*releasev1.Release, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.release, nil
}

func (f *fakeReleaseServer) ListReleases(_ context.Context, req *releasev1.ListReleasesRequest) (*releasev1.ListReleasesResponse, error) {
	f.listed = req
	return &releasev1.ListReleasesResponse{Releases: []*releasev1.Release{
		{ReleaseId: "rel-1", ApplicationId: "app-1", BuildId: "b-1", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"}, TrafficPercentage: 100},
	}}, nil
}

func (f *fakeReleaseServer) PromoteRelease(_ context.Context, req *releasev1.PromoteReleaseRequest) (*releasev1.Release, error) {
	f.promoted = req
	return &releasev1.Release{ReleaseId: req.ReleaseId, Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "RollingOut"}}, nil
}

func (f *fakeReleaseServer) RollbackRelease(_ context.Context, req *releasev1.RollbackReleaseRequest) (*releasev1.Release, error) {
	f.rolledBack = req
	return &releasev1.Release{ReleaseId: req.ReleaseId, Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "RollingOut"}}, nil
}

func TestReleasesCreate_SendsContainerEnvAndRollingUpdateByDefault(t *testing.T) {
	// Arrange
	fake := &fakeReleaseServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execReleaseCommand(t, f, stdout, "releases", "create", "--project", "p-1", "--environment", "env-1",
		"--application", "app-1", "--build", "b-1", "--port", "8080", "--config", "cfg", "--env", "A=1", "--env", "B=x=y")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	got := fake.created
	if got == nil || got.ProjectId != "p-1" || got.EnvironmentId != "env-1" || got.ApplicationId != "app-1" || got.BuildId != "b-1" || got.ConfigRef != "cfg" {
		t.Fatalf("CreateRelease got %+v", got)
	}
	if got.Container.GetPort() != 8080 {
		t.Errorf("port = %d", got.Container.GetPort())
	}
	env := got.Container.GetEnv()
	if len(env) != 2 || env[0].Name != "A" || env[0].Value != "1" || env[1].Name != "B" || env[1].Value != "x=y" {
		t.Errorf("env = %v, want A=1 and B=x=y (split on the first '=')", env)
	}
	if got.RolloutStrategy != nil {
		t.Errorf("rollout = %v, want unset so the server defaults to ROLLING_UPDATE", got.RolloutStrategy)
	}
	if !strings.Contains(stdout.String(), "rel-1") {
		t.Errorf("output = %q, want the new release's id", stdout.String())
	}
}

func TestReleasesCreate_CanaryStepsAndAnalysisProfile(t *testing.T) {
	// Arrange
	fake := &fakeReleaseServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execReleaseCommand(t, f, stdout, "releases", "create", "--project", "p-1", "--environment", "env-1",
		"--application", "app-1", "--build", "b-1", "--port", "80",
		"--rollout", "canary", "--canary-step", "10", "--canary-step", "50", "--analysis-profile", "default")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	rs := fake.created.GetRolloutStrategy()
	if rs.GetType() != releasev1.RolloutType_ROLLOUT_TYPE_CANARY {
		t.Errorf("type = %v", rs.GetType())
	}
	steps := rs.GetCanarySteps()
	if len(steps) != 2 || steps[0].Weight != 10 || steps[1].Weight != 50 {
		t.Errorf("steps = %v", steps)
	}
	if !rs.GetAnalysis().GetEnabled() || rs.GetAnalysis().GetProfile() != "default" {
		t.Errorf("analysis = %v", rs.GetAnalysis())
	}
}

func TestReleasesCreate_RejectsBadInputBeforeCallingServer(t *testing.T) {
	base := []string{"releases", "create", "--project", "p-1", "--environment", "env-1", "--application", "app-1", "--build", "b-1", "--port", "80"}
	cases := map[string][]string{
		"unknown rollout":         {"--rollout", "bluegreen"},
		"env without equals":      {"--env", "NOEQUALS"},
		"env with empty name":     {"--env", "=v"},
		"canary steps on rolling": {"--canary-step", "10"},
		"canary without steps":    {"--rollout", "canary"},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			fake := &fakeReleaseServer{}
			f, stdout := newTestFactory(t, fake)

			// Act
			err := execReleaseCommand(t, f, stdout, append(append([]string{}, base...), extra...)...)

			// Assert
			if err == nil {
				t.Fatal("want an error")
			}
			if fake.created != nil {
				t.Errorf("server was called with %+v; validation must fail client-side", fake.created)
			}
		})
	}
}

func TestReleasesGet_PrintsStatusAndTraffic(t *testing.T) {
	// Arrange
	fake := &fakeReleaseServer{release: &releasev1.Release{
		ReleaseId: "rel-1", ApplicationId: "app-1", BuildId: "b-1",
		Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "RollingOut"}, TrafficPercentage: 20,
	}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execReleaseCommand(t, f, stdout, "releases", "get", "rel-1", "--project", "p-1", "--environment", "env-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	out := stdout.String()
	for _, want := range []string{"rel-1", "app-1", "b-1", "In progress", "RollingOut", "20"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestReleasesGet_NotFoundIsFriendly(t *testing.T) {
	// Arrange
	fake := &fakeReleaseServer{getErr: status.Error(codes.NotFound, "no such release")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execReleaseCommand(t, f, stdout, "releases", "get", "rel-x", "--project", "p-1", "--environment", "env-1")

	// Assert
	if err == nil {
		t.Fatal("want an error")
	}
}

func TestReleasesList_RequiresApplicationAndFiltersByIt(t *testing.T) {
	// Arrange
	fake := &fakeReleaseServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	missing := execReleaseCommand(t, f, stdout, "releases", "list", "--project", "p-1", "--environment", "env-1")
	err := execReleaseCommand(t, f, stdout, "releases", "list", "--project", "p-1", "--environment", "env-1", "--application", "app-1")

	// Assert
	if missing == nil {
		t.Error("list without --application: want an error, the RPC lists one Application's Releases")
	}
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.listed == nil || fake.listed.ApplicationId != "app-1" {
		t.Errorf("ListReleases got %+v", fake.listed)
	}
	if !strings.Contains(stdout.String(), "rel-1") {
		t.Errorf("output = %q", stdout.String())
	}
}

func TestReleasesPromoteAndRollback_SendIdentifiers(t *testing.T) {
	// Arrange
	fake := &fakeReleaseServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	promoteErr := execReleaseCommand(t, f, stdout, "releases", "promote", "rel-2", "--project", "p-1", "--environment", "env-1")
	rollbackErr := execReleaseCommand(t, f, stdout, "releases", "rollback", "rel-1", "--project", "p-1", "--environment", "env-1")

	// Assert
	if promoteErr != nil || rollbackErr != nil {
		t.Fatalf("promote=%v rollback=%v", promoteErr, rollbackErr)
	}
	if fake.promoted == nil || fake.promoted.ReleaseId != "rel-2" || fake.promoted.ProjectId != "p-1" || fake.promoted.EnvironmentId != "env-1" {
		t.Errorf("promote got %+v", fake.promoted)
	}
	if fake.rolledBack == nil || fake.rolledBack.ReleaseId != "rel-1" {
		t.Errorf("rollback got %+v", fake.rolledBack)
	}
}

func TestReleasesCreate_SendsCommandArgsAndProbes(t *testing.T) {
	// Arrange
	fake := &fakeReleaseServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execReleaseCommand(t, f, stdout, "releases", "create", "--project", "p-1", "--environment", "env-1",
		"--application", "app-1", "--build", "b-1", "--port", "80",
		"--command", "/app/server", "--arg", "--port=80", "--arg", "-v",
		"--readiness-probe", "http:/healthz", "--liveness-probe", "exec:cat /tmp/alive")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	c := fake.created.GetContainer()
	if len(c.GetCommand()) != 1 || c.Command[0] != "/app/server" {
		t.Errorf("command = %v", c.GetCommand())
	}
	if len(c.GetArgs()) != 2 || c.Args[0] != "--port=80" || c.Args[1] != "-v" {
		t.Errorf("args = %v", c.GetArgs())
	}
	if p := c.GetReadinessProbe(); p.GetType() != releasev1.ProbeType_PROBE_TYPE_HTTP || p.GetPath() != "/healthz" {
		t.Errorf("readiness = %v", p)
	}
	if p := c.GetLivenessProbe(); p.GetType() != releasev1.ProbeType_PROBE_TYPE_EXEC || len(p.GetCommand()) != 2 || p.Command[0] != "cat" || p.Command[1] != "/tmp/alive" {
		t.Errorf("liveness = %v", p)
	}
}

func TestReleasesCreate_TCPProbeAndDefaultsUnset(t *testing.T) {
	// Arrange
	fake := &fakeReleaseServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execReleaseCommand(t, f, stdout, "releases", "create", "--project", "p-1", "--environment", "env-1",
		"--application", "app-1", "--build", "b-1", "--port", "80", "--readiness-probe", "tcp")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	c := fake.created.GetContainer()
	if c.GetReadinessProbe().GetType() != releasev1.ProbeType_PROBE_TYPE_TCP {
		t.Errorf("readiness = %v", c.GetReadinessProbe())
	}
	if c.LivenessProbe != nil || len(c.Command) != 0 || len(c.Args) != 0 {
		t.Errorf("container = %v, want liveness/command/args unset", c)
	}
}

func TestReleasesCreate_RejectsBadProbeBeforeCallingServer(t *testing.T) {
	base := []string{"releases", "create", "--project", "p-1", "--environment", "env-1", "--application", "app-1", "--build", "b-1", "--port", "80"}
	cases := map[string][]string{
		"unknown probe type": {"--readiness-probe", "grpc"},
		"http without path":  {"--readiness-probe", "http"},
		"http relative path": {"--liveness-probe", "http:healthz"},
		"exec without cmd":   {"--liveness-probe", "exec:"},
		"tcp with argument":  {"--readiness-probe", "tcp:80"},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			fake := &fakeReleaseServer{}
			f, stdout := newTestFactory(t, fake)

			// Act
			err := execReleaseCommand(t, f, stdout, append(append([]string{}, base...), extra...)...)

			// Assert
			if err == nil {
				t.Fatal("want an error")
			}
			if fake.created != nil {
				t.Errorf("server was called with %+v; validation must fail client-side", fake.created)
			}
		})
	}
}

func TestReleasesCreate_PortIsOptionalForAWorker(t *testing.T) {
	// Arrange
	fake := &fakeReleaseServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execReleaseCommand(t, f, stdout, "releases", "create", "--project", "p-1", "--environment", "env-1",
		"--application", "app-1", "--build", "b-1", "--command", "consume")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.created == nil || fake.created.Container.GetPort() != 0 {
		t.Errorf("CreateRelease got %+v, want no port", fake.created)
	}
}

func TestReleasesGet_ShowsTheApplicationURL(t *testing.T) {
	// Arrange
	fake := &fakeReleaseServer{release: &releasev1.Release{ReleaseId: "rel-1", ApplicationId: "app-1"}}
	app := &fakeApplicationServer{app: &applicationv1.Application{ApplicationId: "app-1", Hostname: "web.apps.example.com"}}
	f, stdout := newTestFactoryWithApplication(t, fake, app)

	// Act
	err := execReleaseCommand(t, f, stdout, "releases", "get", "rel-1", "--project", "p-1", "--environment", "env-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !strings.Contains(stdout.String(), "https://web.apps.example.com") {
		t.Errorf("output missing the URL:\n%s", stdout.String())
	}
	if app.got.GetApplicationId() != "app-1" || app.got.GetProjectId() != "p-1" || app.got.GetEnvironmentId() != "env-1" {
		t.Errorf("GetApplication got %+v", app.got)
	}
}

func TestReleasesList_ShowsTheApplicationURL(t *testing.T) {
	// Arrange
	app := &fakeApplicationServer{app: &applicationv1.Application{ApplicationId: "app-1", Hostname: "web.apps.example.com"}}
	f, stdout := newTestFactoryWithApplication(t, &fakeReleaseServer{}, app)

	// Act
	err := execReleaseCommand(t, f, stdout, "releases", "list", "--project", "p-1", "--environment", "env-1", "--application", "app-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !strings.Contains(stdout.String(), "https://web.apps.example.com") {
		t.Errorf("output missing the URL:\n%s", stdout.String())
	}
}

func TestReleasesList_LeavesTheURLEmptyForAWorker(t *testing.T) {
	// Arrange
	app := &fakeApplicationServer{app: &applicationv1.Application{ApplicationId: "app-1"}}
	f, stdout := newTestFactoryWithApplication(t, &fakeReleaseServer{}, app)

	// Act
	err := execReleaseCommand(t, f, stdout, "releases", "list", "--project", "p-1", "--environment", "env-1", "--application", "app-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if strings.Contains(stdout.String(), "https://") {
		t.Errorf("a worker has no hostname, output = %s", stdout.String())
	}
}

func TestReleasesList_StillListsWhenTheApplicationLookupFails(t *testing.T) {
	// Arrange
	app := &fakeApplicationServer{getErr: status.Error(codes.PermissionDenied, "no application access")}
	f, stdout := newTestFactoryWithApplication(t, &fakeReleaseServer{}, app)
	var stderr bytes.Buffer
	root := newTestRootCmd(f)
	root.SetErr(&stderr)

	// Act
	err := clitest.Exec(t, root, stdout, "releases", "list", "--project", "p-1", "--environment", "env-1", "--application", "app-1")

	// Assert
	if err != nil {
		t.Fatalf("a failed URL lookup must not fail the listing: %v", err)
	}
	if !strings.Contains(stdout.String(), "rel-1") {
		t.Errorf("releases missing:\n%s", stdout.String())
	}
	if !strings.Contains(stderr.String(), "URL not shown") {
		t.Errorf("want the lookup failure reported on stderr, got %q", stderr.String())
	}
}

func TestReleasesCreate_PrintsTheNextStepBecauseCreateDoesNotDeploy(t *testing.T) {
	// Arrange
	fake := &fakeReleaseServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execReleaseCommand(t, f, stdout, "releases", "create", "--project", "p-1", "--environment", "env-1",
		"--application", "app-1", "--build", "b-1", "--port", "8080")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.promoted != nil {
		t.Errorf("PromoteRelease was called without --promote: %+v", fake.promoted)
	}
	want := "minerva releases promote rel-1 --project p-1 --environment env-1"
	if !strings.Contains(stdout.String(), want) {
		t.Errorf("output lacks the next step %q:\n%s", want, stdout.String())
	}
}

func TestReleasesCreate_PromoteFlagCreatesAndActivatesInOneCommand(t *testing.T) {
	// Arrange
	fake := &fakeReleaseServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execReleaseCommand(t, f, stdout, "releases", "create", "--project", "p-1", "--environment", "env-1",
		"--application", "app-1", "--build", "b-1", "--port", "8080", "--promote")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.promoted == nil || fake.promoted.ReleaseId != "rel-1" || fake.promoted.ProjectId != "p-1" || fake.promoted.EnvironmentId != "env-1" {
		t.Errorf("promote got %+v, want the just-created rel-1", fake.promoted)
	}
	if !strings.Contains(stdout.String(), "Promoting release rel-1") {
		t.Errorf("output lacks the promote line:\n%s", stdout.String())
	}
	if strings.Contains(stdout.String(), "minerva releases promote") {
		t.Errorf("output still suggests promoting after --promote:\n%s", stdout.String())
	}
}

func TestReleasesCreate_WaitReturnsOnceTheReleaseIsActive(t *testing.T) {
	// Arrange
	fake := &fakeReleaseServer{release: &releasev1.Release{ReleaseId: "rel-1", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"}}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execReleaseCommand(t, f, stdout, "releases", "create", "--project", "p-1", "--environment", "env-1",
		"--application", "app-1", "--build", "b-1", "--port", "8080", "--promote", "--wait")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if !strings.Contains(stdout.String(), "Release rel-1 is active") {
		t.Errorf("output lacks the active line:\n%s", stdout.String())
	}
}

func TestReleasesCreate_WaitFailsWhenTheReleaseFails(t *testing.T) {
	// Arrange
	fake := &fakeReleaseServer{release: &releasev1.Release{ReleaseId: "rel-1", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, Reason: "Failed"}}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execReleaseCommand(t, f, stdout, "releases", "create", "--project", "p-1", "--environment", "env-1",
		"--application", "app-1", "--build", "b-1", "--port", "8080", "--promote", "--wait")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "rel-1") {
		t.Errorf("err = %v, want a failure naming the release", err)
	}
}

func TestReleasesCreate_WaitWithoutPromoteIsRejectedBeforeCallingTheServer(t *testing.T) {
	// Arrange
	fake := &fakeReleaseServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execReleaseCommand(t, f, stdout, "releases", "create", "--project", "p-1", "--environment", "env-1",
		"--application", "app-1", "--build", "b-1", "--port", "8080", "--wait")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "--promote") {
		t.Errorf("err = %v, want a hint to add --promote", err)
	}
	if fake.created != nil {
		t.Error("CreateRelease was called")
	}
}

func TestReleasesCreate_ResolvesApplicationName(t *testing.T) {
	// Arrange
	fake := &fakeReleaseServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execReleaseCommand(t, f, stdout, "releases", "create", "--project", "p-1", "--environment", "env-1",
		"--application", "web", "--build", "b-1", "--port", "8080")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.created == nil || fake.created.ApplicationId != "app-1" {
		t.Fatalf("CreateRelease got %+v, want ApplicationId app-1", fake.created)
	}
}
