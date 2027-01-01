package webhook

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/services/build"
)

const (
	testProjectID = "0194a8c0-0000-7000-8000-000000000001"
	testEnvID     = "0194a8c0-0000-7000-8000-000000000002"
	testSecret    = "topsecret"
)

var testAppID = workloadid.New(workloadid.Application)

type fakeApps struct {
	app *paasv1beta1.Application
	err error
}

func (f fakeApps) FindApplication(context.Context, string, string) (*paasv1beta1.Application, error) {
	return f.app, f.err
}

type fakeSecrets struct {
	secret   string
	err      error
	clusters []string
}

func (f *fakeSecrets) WebhookSecret(ctx context.Context, _ string) ([]byte, error) {
	f.clusters = append(f.clusters, clusterOf(ctx))
	return []byte(f.secret), f.err
}

// clusterOf is the workload cluster a context was routed to, "" if none.
func clusterOf(ctx context.Context) string {
	id, err := kubeclient.ClusterFromContext(ctx)
	if err != nil {
		return ""
	}
	return id
}

type fakeBuilds struct {
	existing   []paasv1beta1.Build
	triggerErr error
	// triggerErrByApp fails TriggerBuild only for the named Applications.
	triggerErrByApp map[string]error
	triggered       []build.TriggerInput
	// clusters records the cluster each TriggerBuild/ListBuilds call was routed to.
	clusters []string
}

func (f *fakeBuilds) TriggerBuild(ctx context.Context, in build.TriggerInput) (*paasv1beta1.Build, error) {
	f.clusters = append(f.clusters, clusterOf(ctx))
	if f.triggerErr != nil {
		return nil, f.triggerErr
	}
	if err := f.triggerErrByApp[in.ApplicationID]; err != nil {
		return nil, err
	}
	f.triggered = append(f.triggered, in)
	return &paasv1beta1.Build{Name: "build-1"}, nil
}

func (f *fakeBuilds) ListBuilds(ctx context.Context, _, _, _ string, _ int, _ string) ([]paasv1beta1.Build, string, error) {
	f.clusters = append(f.clusters, clusterOf(ctx))
	return f.existing, "", nil
}

func autoBuildApp(enabled bool) *paasv1beta1.Application {
	return &paasv1beta1.Application{
		Name: testAppID,
		Labels: map[string]string{
			paasv1beta1.LabelProjectID:     testProjectID,
			paasv1beta1.LabelEnvironmentID: testEnvID,
		},
		Spec: paasv1beta1.ApplicationSpec{AutoBuild: &paasv1beta1.AutoBuildSpec{
			Enabled: enabled, URL: "https://example.com/r.git", Branch: "main", CredentialRef: "cred-1", ContextDir: "services/api", DockerfilePath: "deploy/Dockerfile",
		}},
	}
}

func buildAt(commit string, phase paasv1beta1.BuildPhase) paasv1beta1.Build {
	return paasv1beta1.Build{
		Spec:   paasv1beta1.BuildSpec{Source: paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceGit, Git: &paasv1beta1.GitSource{Ref: commit}}},
		Status: paasv1beta1.BuildStatus{Phase: phase},
	}
}

type harness struct {
	apps    fakeApps
	secrets *fakeSecrets
	builds  *fakeBuilds
	fired   []string
	cluster string // the cluster segment of the webhook URL
}

func newHarness() *harness {
	return &harness{apps: fakeApps{app: autoBuildApp(true)}, secrets: &fakeSecrets{secret: testSecret}, builds: &fakeBuilds{}, cluster: "default"}
}

func (h *harness) do(id, event, body string, sign bool) *httptest.ResponseRecorder {
	handler := NewHandler(Config{
		Applications: h.apps, Secrets: h.secrets, Builds: h.builds, MaxBodyBytes: 1024,
		OnBuildTriggered: func(_ context.Context, _ *paasv1beta1.Application, _ *paasv1beta1.Build, commit string) {
			h.fired = append(h.fired, commit)
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/webhooks/git/"+h.cluster+"/"+id, bytes.NewBufferString(body))
	req.Header.Set("X-GitHub-Event", event)
	if sign {
		req.Header.Set("X-Hub-Signature-256", githubSignature([]byte(testSecret), []byte(body)))
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func pushBody(branch string) string {
	return `{"ref":"refs/heads/` + branch + `","after":"` + sha1Hex + `"}`
}

func TestHandlerCreatesBuildForMatchingPush(t *testing.T) {
	h := newHarness()

	rec := h.do(testAppID, "push", pushBody("main"), true)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body %s", rec.Code, rec.Body)
	}
	if len(h.builds.triggered) != 1 {
		t.Fatalf("triggered %d builds, want 1", len(h.builds.triggered))
	}
	in := h.builds.triggered[0]
	if in.Trigger != paasv1beta1.BuildTriggerWebhook {
		t.Errorf("Trigger = %q, want webhook", in.Trigger)
	}
	if in.ApplicationID != testAppID || in.ProjectID != testProjectID || in.EnvironmentID != testEnvID {
		t.Errorf("scope = %+v", in)
	}
	g := in.Source.Git
	if in.Source.Type != paasv1beta1.BuildSourceGit || g == nil || g.URL != "https://example.com/r.git" || g.Ref != sha1Hex || g.CredentialRef != "cred-1" || g.ContextDir != "services/api" || g.DockerfilePath != "deploy/Dockerfile" {
		t.Errorf("source = %+v", in.Source)
	}
	if in.Builder != paasv1beta1.BuilderBuildpacks {
		t.Errorf("Builder = %q, want buildpacks default", in.Builder)
	}
	if len(h.fired) != 1 || h.fired[0] != sha1Hex {
		t.Errorf("OnBuildTriggered calls = %v", h.fired)
	}
}

func TestHandlerRoutesEveryClusterCallToTheApplicationsCluster(t *testing.T) {
	h := newHarness()
	h.cluster = "eu"

	rec := h.do(testAppID, "push", pushBody("main"), true)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body %s", rec.Code, rec.Body)
	}
	calls := append(append([]string{}, h.secrets.clusters...), h.builds.clusters...)
	if len(calls) < 3 {
		t.Fatalf("expected secret, list and trigger calls, got %v", calls)
	}
	for _, c := range calls {
		if c != "eu" {
			t.Errorf("a call was routed to %q, want eu (all: %v)", c, calls)
		}
	}
}

func TestHandlerRejectsBeforeProcessing(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*harness)
		id    string
		sign  bool
	}{
		{"unsigned request", func(*harness) {}, testAppID, false},
		{"unknown application", func(h *harness) { h.apps = fakeApps{err: ErrApplicationNotFound} }, testAppID, true},
		{"application has no secret", func(h *harness) { h.secrets = &fakeSecrets{err: ErrSecretNotFound} }, testAppID, true},
		{"malformed application id", func(*harness) {}, "not-an-id", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness()
			tt.setup(h)

			rec := h.do(tt.id, "push", pushBody("main"), tt.sign)

			if rec.Code != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401 (identical for every authentication failure)", rec.Code)
			}
			if len(h.builds.triggered) != 0 {
				t.Error("a Build was created for an unauthenticated request")
			}
		})
	}
}

func TestHandlerAcknowledgesWithoutBuild(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*harness)
		event string
		body  string
	}{
		{"other branch", func(*harness) {}, "push", pushBody("dev")},
		{"ping event", func(*harness) {}, "ping", `{"zen":"x"}`},
		{"autoBuild disabled", func(h *harness) { h.apps = fakeApps{app: autoBuildApp(false)} }, "push", pushBody("main")},
		{"autoBuild unset", func(h *harness) {
			a := autoBuildApp(true)
			a.Spec.AutoBuild = nil
			h.apps = fakeApps{app: a}
		}, "push", pushBody("main")},
		{"commit already built", func(h *harness) {
			h.builds.existing = []paasv1beta1.Build{buildAt(sha1Hex, paasv1beta1.BuildPhaseSucceeded)}
		}, "push", pushBody("main")},
		{"commit already running", func(h *harness) {
			h.builds.existing = []paasv1beta1.Build{buildAt(sha1Hex, paasv1beta1.BuildPhaseRunning)}
		}, "push", pushBody("main")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness()
			tt.setup(h)

			rec := h.do(testAppID, tt.event, tt.body, true)

			if rec.Code != http.StatusOK {
				t.Errorf("status = %d, want 200", rec.Code)
			}
			if len(h.builds.triggered) != 0 {
				t.Error("a Build was created")
			}
		})
	}
}

func TestHandlerRebuildsAfterFailedBuildOfSameCommit(t *testing.T) {
	h := newHarness()
	h.builds.existing = []paasv1beta1.Build{buildAt(sha1Hex, paasv1beta1.BuildPhaseFailed)}

	rec := h.do(testAppID, "push", pushBody("main"), true)

	if rec.Code != http.StatusAccepted || len(h.builds.triggered) != 1 {
		t.Fatalf("status = %d, builds = %d; a failed Build must not block a retry", rec.Code, len(h.builds.triggered))
	}
}

func TestHandlerRebuildsAfterCancelledBuildOfSameCommit(t *testing.T) {
	h := newHarness()
	h.builds.existing = []paasv1beta1.Build{buildAt(sha1Hex, paasv1beta1.BuildPhaseCancelled)}

	rec := h.do(testAppID, "push", pushBody("main"), true)

	if rec.Code != http.StatusAccepted || len(h.builds.triggered) != 1 {
		t.Fatalf("status = %d, builds = %d; a cancelled Build must not block a retry", rec.Code, len(h.builds.triggered))
	}
}

func TestHandlerMapsTriggerErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"queue full is 429 so the sender retries", build.ErrBuildQueueFull, http.StatusTooManyRequests},
		{"namespace not ready is 503", &build.NamespaceNotReadyError{Reason: "Pending"}, http.StatusServiceUnavailable},
		{"invalid argument is 422", build.ErrInvalidArgument, http.StatusUnprocessableEntity},
		{"anything else is 500", errors.New("boom"), http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness()
			h.builds.triggerErr = tt.err

			rec := h.do(testAppID, "push", pushBody("main"), true)

			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
			if strings.Contains(rec.Body.String(), "boom") {
				t.Error("internal error text leaked to the sender")
			}
		})
	}
}

func TestHandlerRejectsOversizedBody(t *testing.T) {
	h := newHarness()

	rec := h.do(testAppID, "push", strings.Repeat("x", 2048), true)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413", rec.Code)
	}
}

func TestHandlerRejectsMalformedSignedPayload(t *testing.T) {
	h := newHarness()

	rec := h.do(testAppID, "push", `{"ref":"refs/heads/main","after":"--upload-pack=x"}`, true)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

// A signed delivery can be sent again at any time. Once a newer push has been
// built, an old failed commit is not built again over it.
func TestHandlerIgnoresARedeliveredCommitThatANewerPushReplaced(t *testing.T) {
	at := func(b paasv1beta1.Build, minute int, trigger string) paasv1beta1.Build {
		b.CreationTimestamp = metav1.NewTime(time.Date(2026, 1, 1, 0, minute, 0, 0, time.UTC))
		b.Annotations = map[string]string{paasv1beta1.AnnotationBuildTrigger: trigger}
		return b
	}
	old := at(buildAt(sha1Hex, paasv1beta1.BuildPhaseFailed), 1, paasv1beta1.BuildTriggerWebhook)
	newer := buildAt(strings.Repeat("b", 40), paasv1beta1.BuildPhaseSucceeded)
	cases := map[string]struct {
		builds    []paasv1beta1.Build
		triggered int
	}{
		"a newer push was built":            {[]paasv1beta1.Build{old, at(newer, 2, paasv1beta1.BuildTriggerWebhook)}, 0},
		"a newer build was started by hand": {[]paasv1beta1.Build{old, at(newer, 2, "")}, 1},
		"the other push is older":           {[]paasv1beta1.Build{old, at(newer, 0, paasv1beta1.BuildTriggerWebhook)}, 1},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h := newHarness()
			h.builds.existing = tc.builds

			// Act
			h.do(testAppID, "push", pushBody("main"), true)

			// Assert
			if len(h.builds.triggered) != tc.triggered {
				t.Fatalf("builds = %d, want %d", len(h.builds.triggered), tc.triggered)
			}
		})
	}
}
