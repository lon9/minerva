package function_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

type fakeFunctionServer struct {
	functionv1.UnimplementedFunctionServiceServer

	current   *functionv1.Function
	created   *functionv1.CreateFunctionRequest
	updated   *functionv1.UpdateFunctionRequest
	deleted   *functionv1.DeleteFunctionRequest
	versionIn *functionv1.CreateFunctionVersionRequest
	activated *functionv1.ActivateFunctionVersionRequest
	deployed  *functionv1.DeployFunctionRequest
	listedV   *functionv1.ListFunctionVersionsRequest
	// versions, when set, is what ListFunctionVersions answers.
	versions []*functionv1.FunctionVersion
}

func (f *fakeFunctionServer) CreateFunction(_ context.Context, r *functionv1.CreateFunctionRequest) (*functionv1.Function, error) {
	f.created = r
	return &functionv1.Function{FunctionId: "fn-1", Name: r.Name, Settings: r.Settings, Hostname: r.Name + "-ab12.apps.example.com"}, nil
}

func (f *fakeFunctionServer) GetFunction(_ context.Context, r *functionv1.GetFunctionRequest) (*functionv1.Function, error) {
	if f.current != nil {
		return f.current, nil
	}
	return &functionv1.Function{FunctionId: r.FunctionId, Name: "hello", ActiveVersionRef: "v-1", Hostname: "hello-ab12.apps.example.com"}, nil
}

func (f *fakeFunctionServer) ListFunctions(context.Context, *functionv1.ListFunctionsRequest) (*functionv1.ListFunctionsResponse, error) {
	return &functionv1.ListFunctionsResponse{Functions: []*functionv1.Function{
		{FunctionId: "fn-1", Name: "hello", Settings: &functionv1.FunctionSettings{DisplayName: "Hello", InvocationAuth: functionv1.FunctionAuth_FUNCTION_AUTH_PUBLIC}},
	}}, nil
}

func (f *fakeFunctionServer) UpdateFunction(_ context.Context, r *functionv1.UpdateFunctionRequest) (*functionv1.Function, error) {
	f.updated = r
	return &functionv1.Function{FunctionId: r.FunctionId, Settings: r.GetResource().GetSettings()}, nil
}

func (f *fakeFunctionServer) DeleteFunction(_ context.Context, r *functionv1.DeleteFunctionRequest) (*functionv1.DeleteFunctionResponse, error) {
	f.deleted = r
	return &functionv1.DeleteFunctionResponse{}, nil
}

func (f *fakeFunctionServer) CreateFunctionVersion(_ context.Context, r *functionv1.CreateFunctionVersionRequest) (*functionv1.FunctionVersion, error) {
	f.versionIn = r
	return &functionv1.FunctionVersion{FunctionVersionId: "v-2", FunctionId: r.FunctionId, BuildId: r.BuildId, Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Pending"}}, nil
}

func (f *fakeFunctionServer) GetFunctionVersion(_ context.Context, r *functionv1.GetFunctionVersionRequest) (*functionv1.FunctionVersion, error) {
	return &functionv1.FunctionVersion{FunctionVersionId: r.FunctionVersionId, Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Ready"}}, nil
}

func (f *fakeFunctionServer) ListFunctionVersions(_ context.Context, r *functionv1.ListFunctionVersionsRequest) (*functionv1.ListFunctionVersionsResponse, error) {
	f.listedV = r
	if f.versions != nil {
		return &functionv1.ListFunctionVersionsResponse{Versions: f.versions}, nil
	}
	return &functionv1.ListFunctionVersionsResponse{Versions: []*functionv1.FunctionVersion{
		{FunctionVersionId: "v-2", BuildId: "b-2", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Ready"}},
	}}, nil
}

func (f *fakeFunctionServer) ActivateFunctionVersion(_ context.Context, r *functionv1.ActivateFunctionVersionRequest) (*functionv1.Function, error) {
	f.activated = r
	return &functionv1.Function{FunctionId: r.FunctionId, ActiveVersionRef: r.FunctionVersionId}, nil
}

func (f *fakeFunctionServer) DeployFunction(_ context.Context, r *functionv1.DeployFunctionRequest) (*functionv1.DeployFunctionResponse, error) {
	f.deployed = r
	return &functionv1.DeployFunctionResponse{BuildId: "b-9"}, nil
}

func TestCreate_MapsFlagsToSettings(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "create", "--project", "p-1", "--environment", "e-1",
		"--name", "hello", "--display-name", "Hello", "--concurrency", "5", "--timeout", "60",
		"--min-instances", "1", "--max-instances", "20", "--cpu-limit", "500m", "--memory-limit", "256Mi",
		"--invocation-auth", "public", "--schedule", "nightly|0 3 * * *|POST|/run")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\n%s", err, stdout.String())
	}
	got := fake.created
	if got.ProjectId != "p-1" || got.EnvironmentId != "e-1" || got.Name != "hello" {
		t.Fatalf("CreateFunction got %+v", got)
	}
	s := got.Settings
	if s.DisplayName != "Hello" || s.Concurrency != 5 || s.TimeoutSeconds != 60 ||
		s.Scaling.GetMinInstances() != 1 || s.Scaling.GetMaxInstances() != 20 ||
		s.Resources.GetLimits().GetCpu() != "500m" || s.Resources.GetLimits().GetMemory() != "256Mi" ||
		s.InvocationAuth != functionv1.FunctionAuth_FUNCTION_AUTH_PUBLIC {
		t.Errorf("settings %+v", s)
	}
	if len(s.Schedules) != 1 || s.Schedules[0].Name != "nightly" || s.Schedules[0].Cron != "0 3 * * *" ||
		s.Schedules[0].Method != "POST" || s.Schedules[0].Path != "/run" {
		t.Errorf("schedules %+v", s.Schedules)
	}
	if !strings.Contains(stdout.String(), "fn-1") || !strings.Contains(stdout.String(), "hello-ab12.apps.example.com") {
		t.Errorf("output lacks id and hostname:\n%s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "URL") || !strings.Contains(stdout.String(), "https://hello-ab12.apps.example.com") {
		t.Errorf("output lacks the function URL:\n%s", stdout.String())
	}
}

func TestCreate_DefaultsToIAMInvocationAuth(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "create", "--project", "p-1", "--environment", "e-1", "--name", "hello", "--display-name", "Hello")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if got := fake.created.Settings.InvocationAuth; got != functionv1.FunctionAuth_FUNCTION_AUTH_IAM {
		t.Errorf("invocation_auth = %v, want IAM", got)
	}
}

func TestCreate_RejectsUnknownInvocationAuthBeforeTheCall(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "create", "--project", "p-1", "--environment", "e-1",
		"--name", "hello", "--display-name", "Hello", "--invocation-auth", "anyone")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "--invocation-auth") || fake.created != nil {
		t.Errorf("err=%v created=%v, want a flag error and no call", err, fake.created)
	}
}

func TestCreate_RejectsMalformedSchedule(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "create", "--project", "p-1", "--environment", "e-1",
		"--name", "hello", "--display-name", "Hello", "--schedule", "nightly,0 3 * * *")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "--schedule") || fake.created != nil {
		t.Errorf("err=%v, want a --schedule format error and no call", err)
	}
}

func TestList_ShowsFunctions(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeFunctionServer{})

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "list", "--project", "p-1", "--environment", "e-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	for _, want := range []string{"fn-1", "hello", "public"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, stdout.String())
		}
	}
}

func TestGet_ShowsTheFunction(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeFunctionServer{})

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "get", fnID, "--project", "p-1", "--environment", "e-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !strings.Contains(stdout.String(), "v-1") || !strings.Contains(stdout.String(), "hello-ab12.apps.example.com") {
		t.Errorf("output:\n%s", stdout.String())
	}
}

func TestUpdate_ChangesOnlyTheGivenFlags(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{current: &functionv1.Function{FunctionId: "fn-1", Settings: &functionv1.FunctionSettings{
		DisplayName: "Hello", Concurrency: 5, TimeoutSeconds: 60,
		InvocationAuth: functionv1.FunctionAuth_FUNCTION_AUTH_IAM,
		Schedules:      []*functionv1.FunctionSchedule{{Name: "keep", Cron: "* * * * *", Method: "GET", Path: "/"}},
	}}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "update", fnID, "--project", "p-1", "--environment", "e-1", "--timeout", "120")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	s := fake.updated.Resource.Settings
	if s.TimeoutSeconds != 120 || s.Concurrency != 5 || s.DisplayName != "Hello" || len(s.Schedules) != 1 ||
		s.InvocationAuth != functionv1.FunctionAuth_FUNCTION_AUTH_IAM {
		t.Errorf("updated settings %+v", s)
	}
}

func TestUpdate_SendsAMaskOfTheGivenFlagsAndTheReadEtag(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{current: &functionv1.Function{FunctionId: "fn-1", Etag: "42", Settings: &functionv1.FunctionSettings{DisplayName: "Hello"}}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "update", fnID, "--project", "p-1", "--environment", "e-1",
		"--timeout", "120", "--max-instances", "3", "--display-name", "Hi")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	want := []string{"settings.display_name", "settings.timeout_seconds", "settings.scaling.max_instances"}
	if got := fake.updated.UpdateMask.GetPaths(); !slices.Equal(got, want) {
		t.Errorf("mask %v, want %v", got, want)
	}
	if fake.updated.Resource.Etag != "42" {
		t.Errorf("etag %q, want the one read", fake.updated.Resource.Etag)
	}
}

func TestUpdate_WithoutSettingFlagsFailsBeforeTheCall(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "update", fnID, "--project", "p-1", "--environment", "e-1")

	// Assert
	if err == nil || fake.updated != nil {
		t.Errorf("err=%v updated=%v, want an error and no update", err, fake.updated)
	}
}

func TestDelete_WithYesDeletes(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "delete", fnID, "--project", "p-1", "--environment", "e-1", "--yes")

	// Assert
	if err != nil || fake.deleted.GetFunctionId() != fnID {
		t.Errorf("err=%v deleted=%v", err, fake.deleted)
	}
}

func TestActivate_SendsTheVersion(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "activate", fnID, "--version", "v-2", "--project", "p-1", "--environment", "e-1")

	// Assert
	if err != nil || fake.activated.GetFunctionVersionId() != "v-2" || fake.activated.GetFunctionId() != fnID {
		t.Errorf("err=%v activated=%v", err, fake.activated)
	}
}

func TestDeploy_FromGitSendsSourceRuntimeAndEntryPoint(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "deploy", fnID, "--project", "p-1", "--environment", "e-1",
		"--git-url", "https://git.example.com/a.git", "--git-ref", "main", "--git-context-dir", "fn/hello", "--runtime", "go", "--entry-point", "Handle",
		"--env", "A=1", "--config", "cfg-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\n%s", err, stdout.String())
	}
	got := fake.deployed
	if got.Runtime != "go" || got.EntryPoint != "Handle" || got.ConfigRef != "cfg-1" ||
		got.Source.GetGit().GetUrl() != "https://git.example.com/a.git" || got.Source.GetGit().GetRef() != "main" || got.Source.GetGit().GetContextDir() != "fn/hello" ||
		len(got.Container.GetEnv()) != 1 || got.Container.Env[0].Name != "A" || got.Container.Env[0].Value != "1" {
		t.Errorf("DeployFunction got %+v", got)
	}
	if !strings.Contains(stdout.String(), "b-9") {
		t.Errorf("output lacks the build id:\n%s", stdout.String())
	}
}

func TestDeploy_RequiresExactlyOneSource(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "deploy", fnID, "--project", "p-1", "--environment", "e-1")

	// Assert
	if err == nil || fake.deployed != nil {
		t.Errorf("err=%v deployed=%v, want a source error and no call", err, fake.deployed)
	}
}

func TestDeploy_ExistingImageNeedsNoRuntime(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "deploy", fnID, "--project", "p-1", "--environment", "e-1", "--existing-image", "reg/x:1")

	// Assert
	if err != nil || fake.deployed.GetSource().GetExistingImage() != "reg/x:1" {
		t.Errorf("err=%v deployed=%v", err, fake.deployed)
	}
}

func TestVersionsCreate_SendsTheBuild(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "versions", "create", fnID, "--build", "b-2", "--entry-point", "Handle",
		"--project", "p-1", "--environment", "e-1")

	// Assert
	if err != nil || fake.versionIn.BuildId != "b-2" || fake.versionIn.FunctionId != fnID || fake.versionIn.EntryPoint != "Handle" {
		t.Errorf("err=%v req=%v", err, fake.versionIn)
	}
	if !strings.Contains(stdout.String(), "v-2") {
		t.Errorf("output lacks the version id:\n%s", stdout.String())
	}
}

func TestVersionsList_ShowsPhases(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "versions", "list", fnID, "--project", "p-1", "--environment", "e-1")

	// Assert
	if err != nil || fake.listedV.GetFunctionId() != fnID {
		t.Fatalf("err=%v listed=%v", err, fake.listedV)
	}
	for _, want := range []string{"v-2", "b-2", "Available"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, stdout.String())
		}
	}
}

func TestFriendlyErrorIsReturnedOnServerFailure(t *testing.T) {
	// Arrange
	fake := &failingServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "get", fnID, "--project", "p-1", "--environment", "e-1")

	// Assert
	if err == nil {
		t.Fatal("want an error")
	}
}

type failingServer struct {
	functionv1.UnimplementedFunctionServiceServer
}

func (*failingServer) GetFunction(context.Context, *functionv1.GetFunctionRequest) (*functionv1.Function, error) {
	return nil, status.Error(codes.NotFound, "no such function")
}

func TestInvoke_SendsBearerTokenToFunctionHostname(t *testing.T) {
	// Arrange
	var gotAuth, gotPath, gotMethod, gotBody, gotHeader string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotPath, gotMethod = r.Header.Get("Authorization"), r.URL.RequestURI(), r.Method
		gotHeader = r.Header.Get("X-Test")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		_, _ = w.Write([]byte("hello from fn"))
	}))
	t.Cleanup(target.Close)
	srv := &fakeFunctionServer{current: &functionv1.Function{
		FunctionId: "fn-1", ActiveVersionRef: "v-1", Hostname: strings.TrimPrefix(target.URL, "http://"),
		Settings: &functionv1.FunctionSettings{InvocationAuth: functionv1.FunctionAuth_FUNCTION_AUTH_IAM},
	}}
	f, stdout := newTestFactory(t, srv)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "invoke", fnID,
		"--project", "p", "--environment", "e", "--scheme", "http",
		"--method", "POST", "--path", "/run?x=1", "--data", `{"a":1}`, "-H", "X-Test: yes")

	// Assert
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if gotAuth != "Bearer test-token" || gotMethod != "POST" || gotPath != "/run?x=1" || gotBody != `{"a":1}` || gotHeader != "yes" {
		t.Errorf("request = auth %q method %q path %q body %q header %q", gotAuth, gotMethod, gotPath, gotBody, gotHeader)
	}
	if !strings.Contains(stdout.String(), "hello from fn") {
		t.Errorf("stdout = %q, want the response body", stdout.String())
	}
}

func TestInvoke_OmitsTokenForPublicFunction(t *testing.T) {
	// Arrange
	var gotAuth string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
	}))
	t.Cleanup(target.Close)
	srv := &fakeFunctionServer{current: &functionv1.Function{
		FunctionId: "fn-1", ActiveVersionRef: "v-1", Hostname: strings.TrimPrefix(target.URL, "http://"),
		Settings: &functionv1.FunctionSettings{InvocationAuth: functionv1.FunctionAuth_FUNCTION_AUTH_PUBLIC},
	}}
	f, stdout := newTestFactory(t, srv)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "invoke", fnID, "--project", "p", "--environment", "e", "--scheme", "http")

	// Assert
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if gotAuth != "" {
		t.Errorf("Authorization = %q, want none for a PUBLIC function", gotAuth)
	}
}

func TestInvoke_FailsOnNon2xxAndStillPrintsBody(t *testing.T) {
	// Arrange
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("denied"))
	}))
	t.Cleanup(target.Close)
	srv := &fakeFunctionServer{current: &functionv1.Function{FunctionId: "fn-1", Hostname: strings.TrimPrefix(target.URL, "http://")}}
	f, stdout := newTestFactory(t, srv)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "invoke", fnID, "--project", "p", "--environment", "e", "--scheme", "http")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("err = %v, want one naming status 403", err)
	}
	if !strings.Contains(stdout.String(), "denied") {
		t.Errorf("stdout = %q, want the body", stdout.String())
	}
}

func TestInvoke_RejectsFunctionWithoutHostname(t *testing.T) {
	// Arrange
	srv := &fakeFunctionServer{current: &functionv1.Function{FunctionId: "fn-1"}}
	f, stdout := newTestFactory(t, srv)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "invoke", fnID, "--project", "p", "--environment", "e")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "hostname") {
		t.Fatalf("err = %v, want one about the missing hostname", err)
	}
}

func TestCreate_MapsScheduleBodyAndHeaders(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "create", "--project", "p-1", "--environment", "e-1",
		"--name", "hello", "--display-name", "Hello",
		"--schedule", `nightly|0 3 * * *|POST|/run|{"a":1|2}`, "--schedule", "ping|* * * * *|GET|/ping",
		"--schedule-header", "nightly|Content-Type|application/json",
		"--schedule-header", "nightly|X-Token|a|b")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\n%s", err, stdout.String())
	}
	got := fake.created.Settings.Schedules
	if len(got) != 2 {
		t.Fatalf("schedules %+v", got)
	}
	if got[0].Body != `{"a":1|2}` || got[0].Headers["Content-Type"] != "application/json" || got[0].Headers["X-Token"] != "a|b" {
		t.Errorf("nightly = %+v, want the body and both headers (a '|' stays in the last field)", got[0])
	}
	if got[1].Body != "" || len(got[1].Headers) != 0 {
		t.Errorf("ping = %+v, want no body or headers", got[1])
	}
}

func TestCreate_RejectsScheduleHeaderProblems(t *testing.T) {
	cases := map[string][]string{
		"malformed":         {"--schedule", "n|* * * * *|GET|/", "--schedule-header", "n|OnlyKey"},
		"unknown schedule":  {"--schedule", "n|* * * * *|GET|/", "--schedule-header", "other|K|v"},
		"without schedules": {"--schedule-header", "n|K|v"},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			fake := &fakeFunctionServer{}
			f, stdout := newTestFactory(t, fake)
			args := append([]string{"functions", "create", "--project", "p-1", "--environment", "e-1", "--name", "hello", "--display-name", "Hello"}, extra...)

			// Act
			err := execFunctionCommand(t, f, stdout, args...)

			// Assert
			if err == nil || !strings.Contains(err.Error(), "--schedule-header") || fake.created != nil {
				t.Errorf("err=%v created=%v, want a --schedule-header error and no call", err, fake.created)
			}
		})
	}
}

func TestGet_ShowsTriggersThatAreNotRunning(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{current: &functionv1.Function{
		FunctionId: "fn-1", Name: "hello",
		Settings: &functionv1.FunctionSettings{Triggers: []*functionv1.FunctionTrigger{{Name: "orders"}, {Name: "audit"}, {Name: "new"}}},
		TriggerStatuses: []*functionv1.FunctionTriggerStatus{
			{Name: "orders", State: "SubscriptionNotFound"},
			{Name: "audit", State: "Running"},
		},
	}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "get", fnID, "--project", "p-1", "--environment", "e-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	out := stdout.String()
	if !strings.Contains(out, "TRIGGERS") || !strings.Contains(out, "orders:SubscriptionNotFound") {
		t.Errorf("output lacks the failing trigger:\n%s", out)
	}
	if strings.Contains(out, "audit:") {
		t.Errorf("a running trigger must not be listed:\n%s", out)
	}
}

func TestByName_ResolvesTheNameToTheFunctionID(t *testing.T) {
	for _, tt := range []struct {
		verb string
		args []string
	}{
		{"get", nil},
		{"update", []string{"--timeout", "120"}},
		{"delete", []string{"--yes"}},
	} {
		t.Run(tt.verb, func(t *testing.T) {
			// Arrange
			fake := &fakeFunctionServer{}
			f, stdout := newTestFactory(t, fake)
			args := append([]string{"functions", tt.verb, "hello", "--project", "p-1", "--environment", "e-1"}, tt.args...)

			// Act
			err := execFunctionCommand(t, f, stdout, args...)

			// Assert (the fake lists "hello" as fn-1)
			if err != nil {
				t.Fatalf("exec: %v", err)
			}
			switch tt.verb {
			case "update":
				if fake.updated.GetFunctionId() != "fn-1" {
					t.Errorf("updated id %q, want fn-1", fake.updated.GetFunctionId())
				}
			case "delete":
				if fake.deleted.GetFunctionId() != "fn-1" {
					t.Errorf("deleted id %q, want fn-1", fake.deleted.GetFunctionId())
				}
			}
		})
	}
}

func TestByName_UnknownNameFailsBeforeAnyWrite(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "delete", "nope", "--project", "p-1", "--environment", "e-1", "--yes")

	// Assert
	if err == nil || fake.deleted != nil {
		t.Errorf("err=%v deleted=%v, want an error and no delete", err, fake.deleted)
	}
}

func TestOperationsByName_ResolveTheNameToTheFunctionID(t *testing.T) {
	// Arrange (the fake lists the Function named "hello" as fn-1)
	fake := &fakeFunctionServer{}
	f, stdout := newTestFactory(t, fake)
	scope := []string{"--project", "p-1", "--environment", "e-1"}
	run := func(args ...string) error {
		return execFunctionCommand(t, f, stdout, append(args, scope...)...)
	}

	// Act
	deployErr := run("functions", "deploy", "hello", "--existing-image", "reg/x:1")
	activateErr := run("functions", "activate", "hello", "--version", "v-2")
	createErr := run("functions", "versions", "create", "hello", "--build", "b-2", "--entry-point", "Handle")
	listErr := run("functions", "versions", "list", "hello")

	// Assert
	for name, tc := range map[string]struct {
		err error
		id  string
	}{
		"deploy":          {deployErr, fake.deployed.GetFunctionId()},
		"activate":        {activateErr, fake.activated.GetFunctionId()},
		"versions create": {createErr, fake.versionIn.GetFunctionId()},
		"versions list":   {listErr, fake.listedV.GetFunctionId()},
	} {
		if tc.err != nil || tc.id != "fn-1" {
			t.Errorf("%s: err=%v function id %q, want fn-1", name, tc.err, tc.id)
		}
	}
}

type fakeBuildServer struct {
	buildv1.UnimplementedBuildServiceServer
	phase commonv1.ResourcePhase
}

func (b *fakeBuildServer) GetBuild(_ context.Context, r *buildv1.GetBuildRequest) (*buildv1.Build, error) {
	return &buildv1.Build{BuildId: r.BuildId, Status: &commonv1.ResourceStatus{Phase: b.phase, Reason: "Reason"}}, nil
}

func withBuild(b *fakeBuildServer) func(*grpc.Server) {
	return func(s *grpc.Server) { buildv1.RegisterBuildServiceServer(s, b) }
}

func TestDeploy_WaitReturnsOnceTheVersionOfTheBuildIsAvailable(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{versions: []*functionv1.FunctionVersion{
		{FunctionVersionId: "v-9", BuildId: "b-9", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE}},
	}}
	f, stdout := newTestFactory(t, fake, withBuild(&fakeBuildServer{phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE}))

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "deploy", fnID, "--project", "p-1", "--environment", "e-1",
		"--existing-image", "reg/x:1", "--wait")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\n%s", err, stdout.String())
	}
	if !strings.Contains(stdout.String(), "version v-9 is available") {
		t.Errorf("output lacks the success line:\n%s", stdout.String())
	}
}

func TestDeploy_WaitFailsWithoutWaitingForAVersionWhenTheBuildFails(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{}
	f, stdout := newTestFactory(t, fake, withBuild(&fakeBuildServer{phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED}))

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "deploy", fnID, "--project", "p-1", "--environment", "e-1",
		"--existing-image", "reg/x:1", "--wait")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "b-9") || !strings.Contains(err.Error(), "Failed") {
		t.Errorf("err = %v, want a failure naming the build", err)
	}
	if fake.listedV != nil {
		t.Error("listed versions after a failed build; a failed build never produces one")
	}
}

func TestDeploy_WaitFailsWhenTheVersionFails(t *testing.T) {
	// Arrange
	fake := &fakeFunctionServer{versions: []*functionv1.FunctionVersion{
		{FunctionVersionId: "v-9", BuildId: "b-9", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, Reason: "NonRootRequired"}},
	}}
	f, stdout := newTestFactory(t, fake, withBuild(&fakeBuildServer{phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE}))

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "deploy", fnID, "--project", "p-1", "--environment", "e-1",
		"--existing-image", "reg/x:1", "--wait")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "v-9") || !strings.Contains(err.Error(), "NonRootRequired") {
		t.Errorf("err = %v, want a failure naming the version and the reason", err)
	}
}

func TestDeploy_SendsTheRequestID(t *testing.T) {
	fake := &fakeFunctionServer{}
	f, stdout := newTestFactory(t, fake)

	err := execFunctionCommand(t, f, stdout, "functions", "deploy", fnID, "--project", "p-1", "--environment", "e-1",
		"--existing-image", "registry.example.com/fn@sha256:abc", "--request-id", "req-7")

	if err != nil {
		t.Fatalf("exec: %v\n%s", err, stdout.String())
	}
	if fake.deployed.GetRequestId() != "req-7" {
		t.Errorf("request_id = %q, want req-7", fake.deployed.GetRequestId())
	}
}
