package application_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

type fakeApplicationServer struct {
	applicationv1.UnimplementedApplicationServiceServer

	created   *applicationv1.CreateApplicationRequest
	updated   *applicationv1.UpdateApplicationRequest
	suspended *applicationv1.SuspendApplicationRequest
	resumed   *applicationv1.ResumeApplicationRequest
	deleted   *applicationv1.DeleteApplicationRequest
	rotated   *applicationv1.RotateWebhookSecretRequest
	activated *applicationv1.SetAutoActivateRequest
	autoRead  *applicationv1.GetAutoActivateRequest
	autoValue bool
	app       *applicationv1.Application
	getErr    error
}

func (f *fakeApplicationServer) CreateApplication(_ context.Context, req *applicationv1.CreateApplicationRequest) (*applicationv1.Application, error) {
	f.created = req
	// Like the server: an unspecified mode on a web Application means IAM.
	auth := req.AccessAuth
	if auth == applicationv1.ApplicationAuth_APPLICATION_AUTH_UNSPECIFIED && req.Kind != applicationv1.ApplicationKind_APPLICATION_KIND_WORKER {
		auth = applicationv1.ApplicationAuth_APPLICATION_AUTH_IAM
	}
	return &applicationv1.Application{ApplicationId: "app-1", Name: req.Name, DisplayName: req.DisplayName, AccessAuth: auth}, nil
}

func (f *fakeApplicationServer) GetApplication(context.Context, *applicationv1.GetApplicationRequest) (*applicationv1.Application, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.app, nil
}

func (f *fakeApplicationServer) ListApplications(context.Context, *applicationv1.ListApplicationsRequest) (*applicationv1.ListApplicationsResponse, error) {
	return &applicationv1.ListApplicationsResponse{Applications: []*applicationv1.Application{{ApplicationId: "app-1", Name: "web", DisplayName: "Web"}}}, nil
}

func (f *fakeApplicationServer) UpdateApplication(_ context.Context, req *applicationv1.UpdateApplicationRequest) (*applicationv1.Application, error) {
	f.updated = req
	return &applicationv1.Application{ApplicationId: req.ApplicationId, DisplayName: req.GetResource().GetDisplayName(), AccessAuth: req.GetResource().GetAccessAuth()}, nil
}

func (f *fakeApplicationServer) SuspendApplication(_ context.Context, req *applicationv1.SuspendApplicationRequest) (*applicationv1.Application, error) {
	f.suspended = req
	return &applicationv1.Application{ApplicationId: req.ApplicationId, Suspended: true}, nil
}

func (f *fakeApplicationServer) ResumeApplication(_ context.Context, req *applicationv1.ResumeApplicationRequest) (*applicationv1.Application, error) {
	f.resumed = req
	return &applicationv1.Application{ApplicationId: req.ApplicationId}, nil
}

func (f *fakeApplicationServer) RotateWebhookSecret(_ context.Context, req *applicationv1.RotateWebhookSecretRequest) (*applicationv1.RotateWebhookSecretResponse, error) {
	f.rotated = req
	return &applicationv1.RotateWebhookSecretResponse{Secret: "s3cret-value", WebhookPath: "/webhooks/git/" + req.ApplicationId}, nil
}

func (f *fakeApplicationServer) GetAutoActivate(_ context.Context, req *applicationv1.GetAutoActivateRequest) (*applicationv1.GetAutoActivateResponse, error) {
	f.autoRead = req
	return &applicationv1.GetAutoActivateResponse{AutoActivate: f.autoValue}, nil
}

func (f *fakeApplicationServer) SetAutoActivate(_ context.Context, req *applicationv1.SetAutoActivateRequest) (*applicationv1.SetAutoActivateResponse, error) {
	f.activated = req
	return &applicationv1.SetAutoActivateResponse{AutoActivate: req.AutoActivate}, nil
}

func (f *fakeApplicationServer) DeleteApplication(_ context.Context, req *applicationv1.DeleteApplicationRequest) (*applicationv1.DeleteApplicationResponse, error) {
	f.deleted = req
	return &applicationv1.DeleteApplicationResponse{}, nil
}

func TestApplicationsCreate_SendsRequest(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "create", "--project", "p-1", "--environment", "env-1", "--name", "web")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.created == nil || fake.created.ProjectId != "p-1" || fake.created.EnvironmentId != "env-1" || fake.created.DisplayName != "web" {
		t.Errorf("CreateApplication got %+v", fake.created)
	}
	if !strings.Contains(stdout.String(), "app-1") {
		t.Errorf("output = %q, want the new application's id", stdout.String())
	}
}

func TestApplicationsCreate_RequiresEnvironmentFlag(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeApplicationServer{})

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "create", "--project", "p-1", "--name", "web")

	// Assert
	if err == nil {
		t.Fatal("expected an error for the missing --environment flag")
	}
}

func TestApplicationsCreate_RequiresNameFlag(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeApplicationServer{})

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "create", "--project", "p-1", "--environment", "env-1")

	// Assert
	if err == nil {
		t.Fatal("expected an error for the missing --name flag")
	}
}

func TestApplicationsGet_PrintsApplicationWithSuspendedState(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{app: &applicationv1.Application{ApplicationId: "app-1", DisplayName: "web", Suspended: true}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "get", appID, "--project", "p-1", "--environment", "env-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	for _, want := range []string{"web", "SUSPENDED", "true"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output = %q, want it to contain %q", stdout.String(), want)
		}
	}
}

func TestApplicationsGet_PropagatesError(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{getErr: status.Error(codes.NotFound, "no such application")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "get", "missing", "--project", "p-1", "--environment", "env-1")

	// Assert
	if err == nil {
		t.Fatal("expected an error")
	}
}

func TestApplicationsList_PrintsApplications(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeApplicationServer{})

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "list", "--project", "p-1", "--environment", "env-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !strings.Contains(stdout.String(), "web") {
		t.Errorf("output = %q, want the application's name", stdout.String())
	}
}

func TestApplicationsUpdate_SendsDisplayName(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{app: &applicationv1.Application{ApplicationId: appID, Etag: "e1"}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "update", appID, "--project", "p-1", "--environment", "env-1", "--display-name", "renamed")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if got := fake.updated.GetResource().GetEtag(); got != "e1" {
		t.Errorf("etag = %q, want the one read", got)
	}
	if fake.updated == nil || fake.updated.ApplicationId != appID || fake.updated.GetResource().GetDisplayName() != "renamed" || !slices.Equal(fake.updated.GetUpdateMask().GetPaths(), []string{"display_name"}) {
		t.Errorf("UpdateApplication got %+v", fake.updated)
	}
}

func TestApplicationsSuspend_SendsIDs(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "suspend", appID, "--project", "p-1", "--environment", "env-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.suspended == nil || fake.suspended.ApplicationId != appID || fake.suspended.EnvironmentId != "env-1" || fake.suspended.ProjectId != "p-1" {
		t.Errorf("SuspendApplication got %+v", fake.suspended)
	}
	if !strings.Contains(stdout.String(), "Suspended") {
		t.Errorf("output = %q, want a suspended confirmation", stdout.String())
	}
}

func TestApplicationsResume_SendsIDs(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "resume", appID, "--project", "p-1", "--environment", "env-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.resumed == nil || fake.resumed.ApplicationId != appID {
		t.Errorf("ResumeApplication got %+v", fake.resumed)
	}
	if !strings.Contains(stdout.String(), "Resumed") {
		t.Errorf("output = %q, want a resumed confirmation", stdout.String())
	}
}

func TestApplicationsDelete_WithYesDeletes(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "delete", appID, "--project", "p-1", "--environment", "env-1", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.deleted == nil || fake.deleted.ApplicationId != appID {
		t.Errorf("DeleteApplication got %+v", fake.deleted)
	}
}

func TestApplicationsDelete_NonInteractiveSkipsPrompt(t *testing.T) {
	// Arrange (cmdutil.Confirm auto-confirms without a terminal, design doc 7 章)
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "delete", appID, "--project", "p-1", "--environment", "env-1", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.deleted == nil || fake.deleted.ApplicationId != appID {
		t.Errorf("DeleteApplication got %+v", fake.deleted)
	}
}

func TestApplicationsCreate_SendsNameAndDefaultsDisplayNameToIt(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "create", "--project", "p-1", "--environment", "env-1", "--name", "myapp")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.created == nil || fake.created.Name != "myapp" || fake.created.DisplayName != "myapp" {
		t.Errorf("CreateApplication got %+v, want name and display name myapp", fake.created)
	}
}

func TestApplicationsGet_PrintsDefaultHostname(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{app: &applicationv1.Application{ApplicationId: "app-1", DisplayName: "web", Hostname: "myapp-1a2b3c.apps.example.com"}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "get", appID, "--project", "p-1", "--environment", "env-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	for _, want := range []string{"HOSTNAME", "myapp-1a2b3c.apps.example.com"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output = %q, want it to contain %q", stdout.String(), want)
		}
	}
}

var scalingFlags = []string{"--min-replicas", "2", "--max-replicas", "5", "--scaling-metric", "memory", "--target-utilization", "70"}

func TestApplicationsCreate_SendsScalingAndResources(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)
	args := append([]string{"applications", "create", "--project", "p-1", "--environment", "env-1", "--name", "web",
		"--cpu-request", "250m", "--memory-request", "128Mi", "--cpu-limit", "500m", "--memory-limit", "256Mi"}, scalingFlags...)

	// Act
	err := execApplicationCommand(t, f, stdout, args...)

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	sc := fake.created.GetScaling()
	if sc.GetMinReplicas() != 2 || sc.GetMaxReplicas() != 5 || sc.GetMetric() != applicationv1.ScalingMetric_SCALING_METRIC_MEMORY || sc.GetTargetUtilization() != 70 {
		t.Errorf("scaling = %v", sc)
	}
	res := fake.created.GetResources()
	if res.GetRequests().GetCpu() != "250m" || res.GetRequests().GetMemory() != "128Mi" || res.GetLimits().GetCpu() != "500m" || res.GetLimits().GetMemory() != "256Mi" {
		t.Errorf("resources = %v", res)
	}
}

func TestApplicationsCreate_OmitsScalingAndResourcesByDefault(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "create", "--project", "p-1", "--environment", "env-1", "--name", "web")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.created.Scaling != nil || fake.created.Resources != nil {
		t.Errorf("scaling=%v resources=%v, want both unset so the server applies its defaults", fake.created.Scaling, fake.created.Resources)
	}
}

func TestApplicationsUpdate_ScalingOnlyMasksOnlyScaling(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)
	args := append([]string{"applications", "update", appID, "--project", "p-1", "--environment", "env-1"}, scalingFlags...)

	// Act
	err := execApplicationCommand(t, f, stdout, args...)

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if !slices.Equal(fake.updated.GetUpdateMask().GetPaths(), []string{"scaling"}) {
		t.Errorf("update_mask = %v, want only scaling", fake.updated.GetUpdateMask().GetPaths())
	}
	if fake.updated.GetResource().GetScaling().GetMaxReplicas() != 5 {
		t.Errorf("scaling = %v", fake.updated.GetResource().GetScaling())
	}
}

func TestApplicationsCreateAndUpdate_RejectBadInputBeforeCallingServer(t *testing.T) {
	create := []string{"applications", "create", "--project", "p-1", "--environment", "env-1", "--name", "web"}
	update := []string{"applications", "update", appID, "--project", "p-1", "--environment", "env-1"}
	cases := map[string]struct {
		base  []string
		extra []string
	}{
		"partial scaling flags":  {create, []string{"--min-replicas", "1"}},
		"unknown scaling metric": {create, []string{"--min-replicas", "1", "--max-replicas", "2", "--scaling-metric", "disk", "--target-utilization", "50"}},
		"update with no changes": {update, nil},
		"update partial scaling": {update, []string{"--max-replicas", "3"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			fake := &fakeApplicationServer{}
			f, stdout := newTestFactory(t, fake)

			// Act
			err := execApplicationCommand(t, f, stdout, append(append([]string{}, tc.base...), tc.extra...)...)

			// Assert
			if err == nil {
				t.Fatal("want an error")
			}
			if fake.created != nil || fake.updated != nil {
				t.Errorf("server was called (created=%+v updated=%+v); validation must fail client-side", fake.created, fake.updated)
			}
		})
	}
}

func TestApplicationsCreate_KindWorkerTakesAName(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "create", "--project", "p-1", "--environment", "env-1", "--name", "queue", "--kind", "worker")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.created == nil || fake.created.Kind != applicationv1.ApplicationKind_APPLICATION_KIND_WORKER || fake.created.Name != "queue" {
		t.Errorf("CreateApplication got %+v, want a named worker", fake.created)
	}
}

func TestApplicationsCreate_KindDefaultsToWeb(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "create", "--project", "p-1", "--environment", "env-1", "--name", "web")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.created.Kind != applicationv1.ApplicationKind_APPLICATION_KIND_WEB {
		t.Errorf("kind = %v, want WEB", fake.created.Kind)
	}
}

func TestApplicationsCreate_RejectsUnknownKind(t *testing.T) {
	cases := map[string][]string{
		"unknown kind": {"--kind", "cron"},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			fake := &fakeApplicationServer{}
			f, stdout := newTestFactory(t, fake)
			args := append([]string{"applications", "create", "--project", "p-1", "--environment", "env-1", "--name", "x"}, extra...)

			err := execApplicationCommand(t, f, stdout, args...)

			if err == nil {
				t.Fatal("expected an error")
			}
			if fake.created != nil {
				t.Errorf("the request must not be sent, got %+v", fake.created)
			}
		})
	}
}

func TestApplicationsGet_PrintsKind(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{app: &applicationv1.Application{ApplicationId: "app-1", Kind: applicationv1.ApplicationKind_APPLICATION_KIND_WORKER}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "get", appID, "--project", "p-1", "--environment", "env-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !strings.Contains(stdout.String(), "worker") {
		t.Errorf("output = %q, want the kind", stdout.String())
	}
}

func TestApplicationsUpdate_SendsAutoBuildSettingsAsAWhole(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "update", appID, "--project", "p-1", "--environment", "env-1",
		"--git-url", "https://git.example.com/acme/app.git", "--git-branch", "main", "--git-builder", "buildkit", "--git-credential", "deploy-key", "--git-context-dir", "services/api", "--git-dockerfile", "deploy/Dockerfile")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	got := fake.updated.GetResource().GetAutoBuild()
	if !slices.Equal(fake.updated.GetUpdateMask().GetPaths(), []string{"auto_build"}) {
		t.Errorf("update_mask = %v, want auto_build", fake.updated.GetUpdateMask().GetPaths())
	}
	if !got.GetEnabled() || got.GetUrl() != "https://git.example.com/acme/app.git" || got.GetBranch() != "main" || got.GetBuilder() != "buildkit" || got.GetCredentialRef() != "deploy-key" || got.GetContextDir() != "services/api" || got.GetDockerfilePath() != "deploy/Dockerfile" {
		t.Errorf("auto_build = %v", got)
	}
}

func TestApplicationsUpdate_AutoBuildFalseKeepsTheSettingsButDisablesThem(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "update", appID, "--project", "p-1", "--environment", "env-1",
		"--git-url", "https://git.example.com/acme/app.git", "--git-branch", "main", "--auto-build=false")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.updated.GetResource().GetAutoBuild() == nil || fake.updated.GetResource().GetAutoBuild().GetEnabled() {
		t.Errorf("auto_build = %v, want present and disabled", fake.updated.GetResource().GetAutoBuild())
	}
}

func TestApplicationsUpdate_AutoBuildAloneTogglesTheStoredSettings(t *testing.T) {
	for flag, enabled := range map[string]bool{"--auto-build=false": false, "--auto-build=true": true} {
		t.Run(flag, func(t *testing.T) {
			// Arrange
			stored := &applicationv1.AutoBuildSettings{Enabled: !enabled, Url: "https://git.example.com/acme/app.git", Branch: "main", Builder: "buildkit", CredentialRef: "deploy-key", ContextDir: "services/api", DockerfilePath: "deploy/Dockerfile"}
			fake := &fakeApplicationServer{app: &applicationv1.Application{ApplicationId: appID, AutoBuild: stored}}
			f, stdout := newTestFactory(t, fake)

			// Act
			err := execApplicationCommand(t, f, stdout, "applications", "update", appID, "--project", "p-1", "--environment", "env-1", flag)

			// Assert
			if err != nil {
				t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
			}
			want := proto.Clone(stored).(*applicationv1.AutoBuildSettings)
			want.Enabled = enabled
			if got := fake.updated.GetResource().GetAutoBuild(); !proto.Equal(got, want) {
				t.Errorf("auto_build = %v, want %v", got, want)
			}
			if !slices.Equal(fake.updated.GetUpdateMask().GetPaths(), []string{"auto_build"}) {
				t.Errorf("update_mask = %v, want auto_build", fake.updated.GetUpdateMask().GetPaths())
			}
		})
	}
}

func TestApplicationsUpdate_AutoBuildAloneNeedsStoredSettings(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{app: &applicationv1.Application{ApplicationId: appID}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "update", appID, "--project", "p-1", "--environment", "env-1", "--auto-build=false")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "--git-url") {
		t.Fatalf("err = %v, want it to ask for the Git settings", err)
	}
	if fake.updated != nil {
		t.Errorf("UpdateApplication was called with %+v", fake.updated)
	}
}

func TestApplicationsUpdate_RejectsIncompleteGitFlagsBeforeCallingServer(t *testing.T) {
	for name, extra := range map[string][]string{
		"url without branch":  {"--git-url", "https://git.example.com/a.git"},
		"branch without url":  {"--git-branch", "main"},
		"builder without url": {"--git-builder", "buildkit"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			fake := &fakeApplicationServer{}
			f, stdout := newTestFactory(t, fake)
			args := append([]string{"applications", "update", appID, "--project", "p-1", "--environment", "env-1"}, extra...)

			// Act
			err := execApplicationCommand(t, f, stdout, args...)

			// Assert
			if err == nil {
				t.Fatal("expected an error")
			}
			if fake.updated != nil {
				t.Errorf("UpdateApplication was called with %+v", fake.updated)
			}
		})
	}
}

func TestApplicationsRotateWebhookSecret_PrintsTheSecretAndPathOnce(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "rotate-webhook-secret", appID, "--project", "p-1", "--environment", "env-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.rotated == nil || fake.rotated.ApplicationId != appID {
		t.Errorf("RotateWebhookSecret got %+v", fake.rotated)
	}
	for _, want := range []string{"s3cret-value", "/webhooks/git/" + appID} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output = %q, want it to contain %q", stdout.String(), want)
		}
	}
}

func TestApplicationsAutoActivate_SendsTheFlagForOnAndOff(t *testing.T) {
	for arg, want := range map[string]bool{"on": true, "off": false} {
		t.Run(arg, func(t *testing.T) {
			// Arrange
			fake := &fakeApplicationServer{}
			f, stdout := newTestFactory(t, fake)

			// Act
			err := execApplicationCommand(t, f, stdout, "applications", "auto-activate", arg, "--project", "p-1", "--environment", "env-1")

			// Assert
			if err != nil {
				t.Fatalf("exec: %v", err)
			}
			if fake.activated == nil || fake.activated.ProjectId != "p-1" || fake.activated.EnvironmentId != "env-1" || fake.activated.AutoActivate != want {
				t.Errorf("SetAutoActivate got %+v, want auto_activate=%t", fake.activated, want)
			}
			if !strings.Contains(stdout.String(), arg) {
				t.Errorf("output = %q, want it to state %q", stdout.String(), arg)
			}
		})
	}
}

func TestApplicationsAutoActivate_WithoutAnArgumentShowsTheCurrentValue(t *testing.T) {
	for want, value := range map[string]bool{"on": true, "off": false} {
		t.Run(want, func(t *testing.T) {
			// Arrange
			fake := &fakeApplicationServer{autoValue: value}
			f, stdout := newTestFactory(t, fake)

			// Act
			err := execApplicationCommand(t, f, stdout, "applications", "auto-activate", "--project", "p-1", "--environment", "env-1")

			// Assert
			if err != nil {
				t.Fatalf("exec: %v", err)
			}
			if fake.autoRead == nil || fake.autoRead.ProjectId != "p-1" || fake.autoRead.EnvironmentId != "env-1" {
				t.Errorf("GetAutoActivate got %+v", fake.autoRead)
			}
			if fake.activated != nil {
				t.Errorf("a read must not write, got %+v", fake.activated)
			}
			if !strings.Contains(stdout.String(), "is "+want) {
				t.Errorf("output = %q, want it to state %q", stdout.String(), want)
			}
		})
	}
}

func TestApplicationsAutoActivate_RejectsAnythingButOnOrOff(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "auto-activate", "maybe", "--project", "p-1", "--environment", "env-1")

	// Assert
	if err == nil {
		t.Fatal("want an error for an argument other than on/off")
	}
	if fake.activated != nil {
		t.Errorf("the server must not be called, got %+v", fake.activated)
	}
}

func TestApplicationsCreate_AccessAuthIsSentAndTheModeInEffectIsPrinted(t *testing.T) {
	cases := map[string]struct {
		args       []string
		want       applicationv1.ApplicationAuth
		wantOutput string
	}{
		"left out means the server default, IAM": {nil, applicationv1.ApplicationAuth_APPLICATION_AUTH_UNSPECIFIED, "access: IAM"},
		"iam":                                    {[]string{"--access-auth", "iam"}, applicationv1.ApplicationAuth_APPLICATION_AUTH_IAM, "access: IAM"},
		"public":                                 {[]string{"--access-auth", "PUBLIC"}, applicationv1.ApplicationAuth_APPLICATION_AUTH_PUBLIC, "access: PUBLIC"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			fake := &fakeApplicationServer{}
			f, stdout := newTestFactory(t, fake)
			args := append([]string{"applications", "create", "--project", "p-1", "--environment", "env-1", "--name", "web"}, tc.args...)

			// Act
			err := execApplicationCommand(t, f, stdout, args...)

			// Assert
			if err != nil {
				t.Fatalf("exec: %v", err)
			}
			if fake.created.AccessAuth != tc.want {
				t.Errorf("access_auth = %v, want %v", fake.created.AccessAuth, tc.want)
			}
			if !strings.Contains(stdout.String(), tc.wantOutput) {
				t.Errorf("output = %q, want it to state %q so the choice is visible", stdout.String(), tc.wantOutput)
			}
		})
	}
}

func TestApplicationsCreateAndUpdate_RejectUnknownAccessAuthBeforeCallingServer(t *testing.T) {
	for _, args := range [][]string{
		{"applications", "create", "--project", "p-1", "--environment", "env-1", "--name", "web", "--access-auth", "basic"},
		{"applications", "update", appID, "--project", "p-1", "--environment", "env-1", "--access-auth", "basic"},
	} {
		// Arrange
		fake := &fakeApplicationServer{}
		f, stdout := newTestFactory(t, fake)

		// Act
		err := execApplicationCommand(t, f, stdout, args...)

		// Assert
		if err == nil || !strings.Contains(err.Error(), "--access-auth") || fake.created != nil || fake.updated != nil {
			t.Errorf("%v: err=%v created=%+v updated=%+v", args[1], err, fake.created, fake.updated)
		}
	}
}

func TestApplicationsUpdate_AccessAuthAloneIsAChange(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "update", appID, "--project", "p-1", "--environment", "env-1", "--access-auth", "public")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.updated.GetResource().GetAccessAuth() != applicationv1.ApplicationAuth_APPLICATION_AUTH_PUBLIC || !slices.Equal(fake.updated.GetUpdateMask().GetPaths(), []string{"access_auth"}) {
		t.Errorf("updated = %+v, want access_auth PUBLIC alone in the mask", fake.updated)
	}
}

func TestApplicationsGet_PrintsAccessAuth(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{app: &applicationv1.Application{ApplicationId: "app-1", DisplayName: "web", AccessAuth: applicationv1.ApplicationAuth_APPLICATION_AUTH_PUBLIC}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "get", appID, "--project", "p-1", "--environment", "env-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	for _, want := range []string{"ACCESS", "PUBLIC"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output = %q, want it to contain %q", stdout.String(), want)
		}
	}
}

func TestApplicationsByName_ResolvesTheNameToTheApplicationID(t *testing.T) {
	// Arrange (the fake lists the Application named "web" as app-1)
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)
	scope := []string{"--project", "p-1", "--environment", "env-1"}

	// Act
	updateErr := execApplicationCommand(t, f, stdout, append([]string{"applications", "update", "web", "--display-name", "renamed"}, scope...)...)
	deleteErr := execApplicationCommand(t, f, stdout, append([]string{"applications", "delete", "web", "--yes"}, scope...)...)

	// Assert
	if updateErr != nil || fake.updated.GetApplicationId() != "app-1" {
		t.Errorf("update: err=%v got %+v", updateErr, fake.updated)
	}
	if deleteErr != nil || fake.deleted.GetApplicationId() != "app-1" {
		t.Errorf("delete: err=%v got %+v", deleteErr, fake.deleted)
	}
}

func TestApplicationsByName_UnknownNameFailsBeforeAnyWrite(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "delete", "nope", "--project", "p-1", "--environment", "env-1", "--yes")

	// Assert
	if err == nil || fake.deleted != nil {
		t.Errorf("err=%v deleted=%v, want an error and no delete", err, fake.deleted)
	}
}

func TestApplicationOperationsByName_ResolveTheNameToTheApplicationID(t *testing.T) {
	// Arrange (the fake lists the Application named "web" as app-1)
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)
	scope := []string{"--project", "p-1", "--environment", "env-1"}

	// Act
	suspendErr := execApplicationCommand(t, f, stdout, append([]string{"applications", "suspend", "web"}, scope...)...)
	resumeErr := execApplicationCommand(t, f, stdout, append([]string{"applications", "resume", "web"}, scope...)...)
	rotateErr := execApplicationCommand(t, f, stdout, append([]string{"applications", "rotate-webhook-secret", "web"}, scope...)...)

	// Assert
	if suspendErr != nil || fake.suspended.GetApplicationId() != "app-1" {
		t.Errorf("suspend: err=%v got %+v", suspendErr, fake.suspended)
	}
	if resumeErr != nil || fake.resumed.GetApplicationId() != "app-1" {
		t.Errorf("resume: err=%v got %+v", resumeErr, fake.resumed)
	}
	if rotateErr != nil || fake.rotated.GetApplicationId() != "app-1" {
		t.Errorf("rotate-webhook-secret: err=%v got %+v", rotateErr, fake.rotated)
	}
}

func TestApplicationsCreate_RequestIDIsSentSoARetryDoesNotFailAsAlreadyExisting(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "create", "--project", "p-1", "--environment", "env-1", "--name", "web", "--request-id", "req-7")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.created.RequestId != "req-7" {
		t.Errorf("request_id = %q, want req-7", fake.created.RequestId)
	}
}
