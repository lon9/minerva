package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/application/githubcred"
	"github.com/lon9/minerva/services/build"
)

const (
	appWebhookSecret = "app-webhook-secret"
	appCredentialID  = "gcr-aaaaaaaaaa"
	appNamespace     = "env-1"
)

type fakeFinder struct {
	creds []githubcred.Credential
	err   error

	gotInstallation, gotRepository int64
}

func (f *fakeFinder) ByRepository(_ context.Context, installationID, repositoryID int64) ([]githubcred.Credential, error) {
	f.gotInstallation, f.gotRepository = installationID, repositoryID
	return f.creds, f.err
}

type fakeCredentialApps struct {
	apps []paasv1beta1.Application
	err  error

	gotCluster, gotNamespace, gotCredential string
}

func (f *fakeCredentialApps) ApplicationsUsingCredential(_ context.Context, clusterID, namespace, credentialName string) ([]paasv1beta1.Application, error) {
	f.gotCluster, f.gotNamespace, f.gotCredential = clusterID, namespace, credentialName
	return f.apps, f.err
}

type fakeInstallations struct {
	installation *paasv1beta1.GitHubInstallation
	getErr       error
	setErr       error

	setID    int64
	setState paasv1beta1.GitHubInstallationState
}

func (f *fakeInstallations) GetInstallation(context.Context, int64) (*paasv1beta1.GitHubInstallation, error) {
	return f.installation, f.getErr
}

func (f *fakeInstallations) SetInstallationState(_ context.Context, id int64, state paasv1beta1.GitHubInstallationState) error {
	f.setID, f.setState = id, state
	return f.setErr
}

type appHarness struct {
	finder        *fakeFinder
	credentialApp *fakeCredentialApps
	installations *fakeInstallations
	builds        *fakeBuilds
	fired         []string
	deliveries    []string
}

func newAppHarness() *appHarness {
	gc := paasv1beta1.GitCredential{
		Name: appCredentialID, Namespace: appNamespace, Labels: map[string]string{paasv1beta1.LabelProjectID: testProjectID},
		Spec: paasv1beta1.GitCredentialSpec{
			Type: paasv1beta1.GitCredentialGitHubApp, Host: "github.com",
			GitHub: &paasv1beta1.GitCredentialGitHub{InstallationID: 7, RepositoryID: 99, RepositoryFullName: "acme/web"},
		},
	}
	app := autoBuildApp(true)
	app.Spec.AutoBuild.URL = "https://github.com/acme/web.git"
	app.Spec.AutoBuild.CredentialRef = appCredentialID
	return &appHarness{
		finder:        &fakeFinder{creds: []githubcred.Credential{{ClusterID: "c1", Credential: gc}}},
		credentialApp: &fakeCredentialApps{apps: []paasv1beta1.Application{*app}},
		installations: &fakeInstallations{installation: &paasv1beta1.GitHubInstallation{
			Spec:   paasv1beta1.GitHubInstallationSpec{InstallationID: 7, ProjectID: testProjectID},
			Status: paasv1beta1.GitHubInstallationStatus{State: paasv1beta1.GitHubInstallationActive},
		}},
		builds: &fakeBuilds{},
	}
}

func appSign(body string) string {
	mac := hmac.New(sha256.New, []byte(appWebhookSecret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func (h *appHarness) do(event, body, signature string) *httptest.ResponseRecorder {
	handler := NewHandler(Config{
		Builds: h.builds, MaxBodyBytes: 1024,
		GitHubApp: &GitHubAppConfig{
			Secret: []byte(appWebhookSecret), Credentials: h.finder, Applications: h.credentialApp, Installations: h.installations,
		},
		OnBuildTriggered: func(ctx context.Context, _ *paasv1beta1.Application, _ *paasv1beta1.Build, commit string) {
			h.fired = append(h.fired, commit)
			h.deliveries = append(h.deliveries, DeliveryID(ctx))
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/webhooks/github-app", bytes.NewBufferString(body))
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-GitHub-Delivery", "delivery-1")
	if signature != "" {
		req.Header.Set("X-Hub-Signature-256", signature)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func (h *appHarness) signed(event, body string) *httptest.ResponseRecorder {
	return h.do(event, body, appSign(body))
}

func appPushBody(ref, after string) string {
	return fmt.Sprintf(`{"ref":%q,"after":%q,"installation":{"id":7},"repository":{"id":99,"full_name":"acme/web"}}`, ref, after)
}

func TestGitHubAppWebhook_pushCreatesABuildForTheApplicationsOfTheRepositorysCredential(t *testing.T) {
	// Arrange
	h := newAppHarness()

	// Act
	rec := h.signed("push", appPushBody("refs/heads/main", sha1Hex))

	// Assert
	require.Equal(t, http.StatusAccepted, rec.Code)
	require.Len(t, h.builds.triggered, 1)
	in := h.builds.triggered[0]
	require.Equal(t, testAppID, in.ApplicationID)
	require.Equal(t, appCredentialID, in.Source.Git.CredentialRef)
	require.Equal(t, sha1Hex, in.Source.Git.Ref)
	require.Equal(t, paasv1beta1.BuildTriggerWebhook, in.Trigger)
	require.EqualValues(t, 7, h.finder.gotInstallation)
	require.EqualValues(t, 99, h.finder.gotRepository)
	require.Equal(t, [3]string{"c1", appNamespace, appCredentialID}, [3]string{h.credentialApp.gotCluster, h.credentialApp.gotNamespace, h.credentialApp.gotCredential})
	require.Equal(t, []string{"c1", "c1"}, h.builds.clusters, "the Build is created on the credential's cluster")
	require.Equal(t, []string{"delivery-1"}, h.deliveries, "the delivery id reaches the audit hook")
}

func TestGitHubAppWebhook_rejectsABadSignatureBeforeAnythingElse(t *testing.T) {
	h := newAppHarness()
	body := appPushBody("refs/heads/main", sha1Hex)
	cases := map[string]string{
		"missing":   "",
		"wrong key": "sha256=" + hex.EncodeToString(make([]byte, 32)),
		"malformed": "sha1=abc",
	}
	for name, signature := range cases {
		t.Run(name, func(t *testing.T) {
			rec := h.do("push", body, signature)

			require.Equal(t, http.StatusUnauthorized, rec.Code)
		})
	}
	require.Empty(t, h.builds.triggered)
	require.Zero(t, h.finder.gotInstallation, "nothing may be looked up for an unauthenticated request")
}

func TestGitHubAppWebhook_isNotServedWithoutTheAppConfigured(t *testing.T) {
	handler := NewHandler(Config{Builds: &fakeBuilds{}})
	req := httptest.NewRequest(http.MethodPost, "/webhooks/github-app", bytes.NewBufferString("{}"))
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestGitHubAppWebhook_pushIsIgnoredWhenNothingIsDue(t *testing.T) {
	cases := map[string]func(*appHarness) (event, body string){
		"another branch": func(*appHarness) (string, string) { return "push", appPushBody("refs/heads/dev", sha1Hex) },
		"a tag":          func(*appHarness) (string, string) { return "push", appPushBody("refs/tags/v1", sha1Hex) },
		"ping":           func(*appHarness) (string, string) { return "ping", `{"zen":"hi"}` },
		"auto build off": func(h *appHarness) (string, string) {
			h.credentialApp.apps[0].Spec.AutoBuild.Enabled = false
			return "push", appPushBody("refs/heads/main", sha1Hex)
		},
		"url of another repository": func(h *appHarness) (string, string) {
			h.credentialApp.apps[0].Spec.AutoBuild.URL = "https://github.com/acme/other.git"
			return "push", appPushBody("refs/heads/main", sha1Hex)
		},
		"url on another host": func(h *appHarness) (string, string) {
			h.credentialApp.apps[0].Spec.AutoBuild.URL = "https://evil.example.com/acme/web.git"
			return "push", appPushBody("refs/heads/main", sha1Hex)
		},
		"no credential for the repository": func(h *appHarness) (string, string) {
			h.finder.creds = nil
			return "push", appPushBody("refs/heads/main", sha1Hex)
		},
		"installation not linked": func(h *appHarness) (string, string) {
			h.installations.getErr = ErrInstallationNotFound
			return "push", appPushBody("refs/heads/main", sha1Hex)
		},
		"installation suspended": func(h *appHarness) (string, string) {
			h.installations.installation.Status.State = paasv1beta1.GitHubInstallationSuspended
			return "push", appPushBody("refs/heads/main", sha1Hex)
		},
		"installation linked to another project": func(h *appHarness) (string, string) {
			h.installations.installation.Spec.ProjectID = "other-project"
			return "push", appPushBody("refs/heads/main", sha1Hex)
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			h := newAppHarness()
			event, body := setup(h)

			rec := h.signed(event, body)

			require.Equal(t, http.StatusOK, rec.Code)
			require.Empty(t, h.builds.triggered)
		})
	}
}

func TestGitHubAppWebhook_pushSkipsACommitThatAlreadyHasABuild(t *testing.T) {
	h := newAppHarness()
	h.builds.existing = []paasv1beta1.Build{buildAt(sha1Hex, paasv1beta1.BuildPhaseRunning)}

	rec := h.signed("push", appPushBody("refs/heads/main", sha1Hex))

	require.Equal(t, http.StatusOK, rec.Code)
	require.Empty(t, h.builds.triggered, "a GitHub redelivery must not build twice")
}

func TestGitHubAppWebhook_pushBuildsEveryMatchingApplication(t *testing.T) {
	h := newAppHarness()
	second := h.credentialApp.apps[0]
	second.Name = "app-bbbbbbbbbb"
	h.credentialApp.apps = append(h.credentialApp.apps, second)

	rec := h.signed("push", appPushBody("refs/heads/main", sha1Hex))

	require.Equal(t, http.StatusAccepted, rec.Code)
	require.Len(t, h.builds.triggered, 2)
}

func TestGitHubAppWebhook_pushAnswersTheMostRetryableFailure(t *testing.T) {
	cases := map[string]struct {
		err  error
		want int
	}{
		"queue full asks for a redelivery":  {build.ErrBuildQueueFull, http.StatusTooManyRequests},
		"namespace not ready":               {&build.NamespaceNotReadyError{}, http.StatusServiceUnavailable},
		"a rejected build is not retryable": {build.ErrInvalidArgument, http.StatusUnprocessableEntity},
		"unexpected":                        {errors.New("boom"), http.StatusInternalServerError},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			h := newAppHarness()
			h.builds.triggerErr = tc.err

			rec := h.signed("push", appPushBody("refs/heads/main", sha1Hex))

			require.Equal(t, tc.want, rec.Code)
		})
	}
}

func TestGitHubAppWebhook_pushLookupFailuresAreRetriedByGitHub(t *testing.T) {
	h := newAppHarness()
	h.finder.err = errors.New("cluster down")

	rec := h.signed("push", appPushBody("refs/heads/main", sha1Hex))

	require.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestGitHubAppWebhook_pushRejectsAMalformedPayload(t *testing.T) {
	h := newAppHarness()

	for _, body := range []string{
		`{"ref":"refs/heads/main","after":"--upload-pack=x","installation":{"id":7},"repository":{"id":99}}`,
		`{"ref":"refs/heads/main","after":"` + sha1Hex + `","repository":{"id":99}}`,
		`{"ref":"refs/heads/main","after":"` + sha1Hex + `","installation":{"id":7}}`,
		`not json`,
	} {
		rec := h.signed("push", body)

		require.Equal(t, http.StatusBadRequest, rec.Code, body)
	}
	require.Empty(t, h.builds.triggered)
}

func TestGitHubAppWebhook_installationEventsMirrorTheState(t *testing.T) {
	cases := map[string]paasv1beta1.GitHubInstallationState{
		"suspend":   paasv1beta1.GitHubInstallationSuspended,
		"unsuspend": paasv1beta1.GitHubInstallationActive,
		"deleted":   paasv1beta1.GitHubInstallationDeleted,
	}
	for action, want := range cases {
		t.Run(action, func(t *testing.T) {
			h := newAppHarness()

			rec := h.signed("installation", fmt.Sprintf(`{"action":%q,"installation":{"id":7}}`, action))

			require.Equal(t, http.StatusOK, rec.Code)
			require.EqualValues(t, 7, h.installations.setID)
			require.Equal(t, want, h.installations.setState)
		})
	}
}

func TestGitHubAppWebhook_otherInstallationActionsAreAcknowledged(t *testing.T) {
	h := newAppHarness()

	rec := h.signed("installation", `{"action":"created","installation":{"id":7}}`)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Zero(t, h.installations.setID)
}

func TestGitHubAppWebhook_aFailedStateWriteIsRetriedByGitHub(t *testing.T) {
	h := newAppHarness()
	h.installations.setErr = errors.New("apiserver down")

	rec := h.signed("installation", `{"action":"suspend","installation":{"id":7}}`)

	require.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestURLIsRepository(t *testing.T) {
	repo := &paasv1beta1.GitCredentialGitHub{RepositoryFullName: "Acme/Web"}
	cases := map[string]bool{
		"https://github.com/acme/web.git":     true,
		"https://github.com/acme/web":         true,
		"https://GitHub.com/ACME/web/":        true,
		"https://github.com/acme/web2.git":    false,
		"http://github.com/acme/web.git":      false,
		"https://github.com.evil.io/acme/web": false,
		"ssh://git@github.com/acme/web.git":   false,
	}
	for rawURL, want := range cases {
		require.Equal(t, want, urlIsRepository(rawURL, repo), rawURL)
	}
	require.False(t, urlIsRepository("https://github.com/acme/web", nil))
}

func TestGitHubAppWebhook_aRejectedApplicationDoesNotHideABuildThatWasCreated(t *testing.T) {
	h := newAppHarness()
	second := h.credentialApp.apps[0]
	second.Name = "app-bbbbbbbbbb"
	h.credentialApp.apps = append(h.credentialApp.apps, second)
	h.builds.triggerErrByApp = map[string]error{"app-bbbbbbbbbb": build.ErrInvalidArgument}

	rec := h.signed("push", appPushBody("refs/heads/main", sha1Hex))

	require.Equal(t, http.StatusAccepted, rec.Code)
	require.Len(t, h.builds.triggered, 1)
}
