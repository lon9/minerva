package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/githubapp"
	"github.com/lon9/minerva/services/application"
	"github.com/lon9/minerva/services/application/githubcred"
)

const githubNamespace = "paas-system"

// fakeGitHubAPI is GitHub as the service sees it.
type fakeGitHubAPI struct {
	userToken    string
	exchangeErr  error
	userHasIDs   map[int64]bool
	installation githubapp.Installation
	getErr       error
	repos        []githubapp.Repository
	listErr      error
	token        githubapp.Token
	mintErr      error

	gotCode                string
	gotMintInstallation    int64
	gotMintRepository      int64
	exchanged, userChecked int
}

func (f *fakeGitHubAPI) InstallURL(state string) string {
	return "https://github.example/install?state=" + state
}
func (f *fakeGitHubAPI) ExchangeOAuthCode(_ context.Context, code string) (string, error) {
	f.exchanged++
	f.gotCode = code
	return f.userToken, f.exchangeErr
}
func (f *fakeGitHubAPI) UserHasInstallation(_ context.Context, _ string, id int64) (bool, error) {
	f.userChecked++
	return f.userHasIDs[id], nil
}
func (f *fakeGitHubAPI) GetInstallation(context.Context, int64) (githubapp.Installation, error) {
	return f.installation, f.getErr
}
func (f *fakeGitHubAPI) ListInstallationRepositories(context.Context, int64) ([]githubapp.Repository, error) {
	return f.repos, f.listErr
}
func (f *fakeGitHubAPI) MintInstallationToken(_ context.Context, installationID, repositoryID int64) (githubapp.Token, error) {
	f.gotMintInstallation, f.gotMintRepository = installationID, repositoryID
	return f.token, f.mintErr
}

type fakeStateSigner struct {
	verifyErr error
	payload   githubapp.StatePayload
	signed    [2]string
}

func (f *fakeStateSigner) Sign(projectID, principalID string) (string, error) {
	f.signed = [2]string{projectID, principalID}
	return "signed-state", nil
}
func (f *fakeStateSigner) Verify(string, string) (githubapp.StatePayload, error) {
	return f.payload, f.verifyErr
}

type fakeCredentialFinder struct {
	creds []githubcred.Credential
	err   error
}

func (f fakeCredentialFinder) ByInstallation(context.Context, int64) ([]githubcred.Credential, error) {
	return f.creds, f.err
}

type githubHarness struct {
	svc    *application.GitHubAppService
	kube   client.Client
	api    *fakeGitHubAPI
	signer *fakeStateSigner
	finder *fakeCredentialFinder
}

func newGitHubHarness(t *testing.T, objs ...client.Object) *githubHarness {
	t.Helper()
	h := &githubHarness{
		kube: newClient(t, objs...),
		api: &fakeGitHubAPI{
			userToken: "ghu_user", userHasIDs: map[int64]bool{7: true},
			installation: githubapp.Installation{ID: 7, AccountLogin: "acme", AccountType: "Organization", RepositorySelection: "selected"},
			repos:        []githubapp.Repository{{ID: 99, FullName: "acme/web", Private: true}},
			token:        githubapp.Token{Value: "ghs_tok", ExpiresAt: time.Date(2026, 10, 20, 13, 0, 0, 0, time.UTC)},
		},
		signer: &fakeStateSigner{payload: githubapp.StatePayload{ProjectID: testProject, PrincipalID: "user-1"}},
		finder: &fakeCredentialFinder{},
	}
	h.svc = application.NewGitHubAppService(h.kube, githubNamespace, h.api, h.signer, h.finder)
	return h
}

func linkedInstallation(projectID string, id int64, state paasv1beta1.GitHubInstallationState) *paasv1beta1.GitHubInstallation {
	return &paasv1beta1.GitHubInstallation{
		Name: paasv1beta1.GitHubInstallationName(id), Namespace: githubNamespace, Labels: map[string]string{paasv1beta1.LabelProjectID: projectID},
		Spec:   paasv1beta1.GitHubInstallationSpec{InstallationID: id, ProjectID: projectID, AccountLogin: "acme", AccountType: "Organization", RepositorySelection: "selected", CreatedBy: "user-1"},
		Status: paasv1beta1.GitHubInstallationStatus{State: state},
	}
}

func githubAppCredential() *paasv1beta1.GitCredential {
	return &paasv1beta1.GitCredential{
		Name: testGitCredentialID, Namespace: testNS,
		Labels: map[string]string{paasv1beta1.LabelProjectID: testProject},
		Spec: paasv1beta1.GitCredentialSpec{
			DisplayName: "acme/web", Type: paasv1beta1.GitCredentialGitHubApp, Host: "github.com",
			GitHub: &paasv1beta1.GitCredentialGitHub{InstallationID: 7, RepositoryID: 99, RepositoryFullName: "acme/web"},
		},
	}
}

// --- InstallURL ---

func TestGitHubAppService_InstallURL_BindsStateToProjectAndPrincipal(t *testing.T) {
	h := newGitHubHarness(t)

	u, err := h.svc.InstallURL(context.Background(), testProject, "user-1")

	require.NoError(t, err)
	require.Equal(t, "https://github.example/install?state=signed-state", u)
	require.Equal(t, [2]string{testProject, "user-1"}, h.signer.signed)
}

// --- CompleteInstallation ---

func TestGitHubAppService_CompleteInstallation_LinksAfterVerifyingTheUserHasAccess(t *testing.T) {
	h := newGitHubHarness(t)

	gi, _, err := h.svc.CompleteInstallation(context.Background(), testProject, "user-1", 7, "code-1", "state-1")

	require.NoError(t, err)
	require.Equal(t, "ghi-7", gi.Name)
	require.Equal(t, testProject, gi.Spec.ProjectID)
	require.Equal(t, "acme", gi.Spec.AccountLogin)
	require.Equal(t, "user-1", gi.Spec.CreatedBy)
	require.Equal(t, paasv1beta1.GitHubInstallationActive, gi.Status.State)
	var stored paasv1beta1.GitHubInstallation
	require.NoError(t, h.kube.Get(context.Background(), client.ObjectKey{Namespace: githubNamespace, Name: "ghi-7"}, &stored))
	require.Equal(t, paasv1beta1.GitHubInstallationActive, stored.Status.State)
	require.Equal(t, "code-1", h.api.gotCode)
}

func TestGitHubAppService_CompleteInstallation_RejectsAnInstallationTheUserCannotAccess(t *testing.T) {
	// Arrange: the callback names installation 8, but GitHub shows the user only 7.
	h := newGitHubHarness(t)

	_, _, err := h.svc.CompleteInstallation(context.Background(), testProject, "user-1", 8, "code-1", "state-1")

	require.ErrorIs(t, err, application.ErrGitHubInstallationForbidden)
	var list paasv1beta1.GitHubInstallationList
	require.NoError(t, h.kube.List(context.Background(), &list))
	require.Empty(t, list.Items, "an unverified installation must never be linked")
}

func TestGitHubAppService_CompleteInstallation_RejectsABadStateBeforeCallingGitHub(t *testing.T) {
	cases := map[string]func(*githubHarness){
		"forged or expired":       func(h *githubHarness) { h.signer.verifyErr = githubapp.ErrInvalidState },
		"state for other project": func(h *githubHarness) { h.signer.payload.ProjectID = "proj-other" },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			h := newGitHubHarness(t)
			setup(h)

			_, _, err := h.svc.CompleteInstallation(context.Background(), testProject, "user-1", 7, "code-1", "state-1")

			require.ErrorIs(t, err, application.ErrGitHubStateInvalid)
			require.ErrorIs(t, err, application.ErrInvalidArgument)
			require.Zero(t, h.api.exchanged, "GitHub must not be called with an untrusted state")
		})
	}
}

func TestGitHubAppService_CompleteInstallation_RejectsAnInstallationLinkedToAnotherProject(t *testing.T) {
	h := newGitHubHarness(t, linkedInstallation("proj-other", 7, paasv1beta1.GitHubInstallationActive))

	_, _, err := h.svc.CompleteInstallation(context.Background(), testProject, "user-1", 7, "code-1", "state-1")

	require.ErrorIs(t, err, application.ErrGitHubInstallationTaken)
}

func TestGitHubAppService_CompleteInstallation_IsIdempotentForTheOwningProject(t *testing.T) {
	h := newGitHubHarness(t, linkedInstallation(testProject, 7, paasv1beta1.GitHubInstallationActive))

	gi, _, err := h.svc.CompleteInstallation(context.Background(), testProject, "user-1", 7, "code-1", "state-1")

	require.NoError(t, err)
	require.Equal(t, testProject, gi.Spec.ProjectID)
}

func TestGitHubAppService_CompleteInstallation_MapsGitHubFailures(t *testing.T) {
	t.Run("rejected oauth code is forbidden", func(t *testing.T) {
		h := newGitHubHarness(t)
		h.api.exchangeErr = githubapp.ErrUserTokenRejected

		_, _, err := h.svc.CompleteInstallation(context.Background(), testProject, "user-1", 7, "bad", "state-1")

		require.ErrorIs(t, err, application.ErrGitHubInstallationForbidden)
	})
	t.Run("github outage is retryable", func(t *testing.T) {
		h := newGitHubHarness(t)
		h.api.getErr = errors.New("502")

		_, _, err := h.svc.CompleteInstallation(context.Background(), testProject, "user-1", 7, "code-1", "state-1")

		require.ErrorIs(t, err, application.ErrGitHubTemporarilyUnavailable)
	})
}

func TestGitHubAppService_CompleteInstallation_RejectsMissingFields(t *testing.T) {
	h := newGitHubHarness(t)

	for _, tc := range []struct {
		id          int64
		code, state string
	}{{0, "c", "s"}, {7, "", "s"}, {7, "c", ""}} {
		_, _, err := h.svc.CompleteInstallation(context.Background(), testProject, "user-1", tc.id, tc.code, tc.state)
		require.ErrorIs(t, err, application.ErrInvalidArgument)
	}
}

// fakeDeletionChecker answers which Projects are deletion reserved.
type fakeDeletionChecker struct {
	requested map[string]bool
	err       error
}

func (f fakeDeletionChecker) DeletionRequested(_ context.Context, projectID string) (bool, error) {
	return f.requested[projectID], f.err
}

func TestGitHubAppService_CompleteInstallation_MovesTheLinkFromADeletionReservedProject(t *testing.T) {
	// Arrange: another principal linked it to a Project that is now deletion reserved.
	old := linkedInstallation("proj-other", 7, paasv1beta1.GitHubInstallationSuspended)
	old.Spec.CreatedBy = "user-0"
	h := newGitHubHarness(t, old)
	h.svc = application.NewGitHubAppService(h.kube, githubNamespace, h.api, h.signer, h.finder,
		application.WithDeletionCheck(fakeDeletionChecker{requested: map[string]bool{"proj-other": true}}))

	// Act
	gi, movedFrom, err := h.svc.CompleteInstallation(context.Background(), testProject, "user-1", 7, "code-1", "state-1")

	// Assert
	require.NoError(t, err)
	require.Equal(t, "proj-other", movedFrom)
	require.Equal(t, testProject, gi.Spec.ProjectID)
	var stored paasv1beta1.GitHubInstallation
	require.NoError(t, h.kube.Get(context.Background(), client.ObjectKey{Namespace: githubNamespace, Name: "ghi-7"}, &stored))
	require.Equal(t, testProject, stored.Spec.ProjectID)
	require.Equal(t, testProject, stored.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, "user-1", stored.Spec.CreatedBy)
	require.Equal(t, paasv1beta1.GitHubInstallationActive, stored.Status.State, "the state is what GitHub reports now")
}

func TestGitHubAppService_CompleteInstallation_KeepsTheLinkOfALiveProject(t *testing.T) {
	cases := map[string]fakeDeletionChecker{
		"the owner is not deletion reserved": {},
		"the owner's state is unknown":       {requested: map[string]bool{"proj-other": true}, err: errors.New("project down")},
	}
	for name, checker := range cases {
		t.Run(name, func(t *testing.T) {
			h := newGitHubHarness(t, linkedInstallation("proj-other", 7, paasv1beta1.GitHubInstallationActive))
			h.svc = application.NewGitHubAppService(h.kube, githubNamespace, h.api, h.signer, h.finder, application.WithDeletionCheck(checker))

			_, _, err := h.svc.CompleteInstallation(context.Background(), testProject, "user-1", 7, "code-1", "state-1")

			require.Error(t, err)
			if checker.err == nil {
				require.ErrorIs(t, err, application.ErrGitHubInstallationTaken)
			}
			var stored paasv1beta1.GitHubInstallation
			require.NoError(t, h.kube.Get(context.Background(), client.ObjectKey{Namespace: githubNamespace, Name: "ghi-7"}, &stored))
			require.Equal(t, "proj-other", stored.Spec.ProjectID)
		})
	}
}

// --- List / Delete ---

func TestGitHubAppService_ListInstallations_ReturnsOnlyTheProjectsInIDOrder(t *testing.T) {
	h := newGitHubHarness(t,
		linkedInstallation(testProject, 9, paasv1beta1.GitHubInstallationActive),
		linkedInstallation(testProject, 7, paasv1beta1.GitHubInstallationActive),
		linkedInstallation("proj-other", 8, paasv1beta1.GitHubInstallationActive))

	items, err := h.svc.ListInstallations(context.Background(), testProject)

	require.NoError(t, err)
	require.Len(t, items, 2)
	require.EqualValues(t, 7, items[0].Spec.InstallationID)
	require.EqualValues(t, 9, items[1].Spec.InstallationID)
}

func TestGitHubAppService_DeleteInstallation(t *testing.T) {
	t.Run("unlinks an unused installation", func(t *testing.T) {
		h := newGitHubHarness(t, linkedInstallation(testProject, 7, paasv1beta1.GitHubInstallationActive))

		require.NoError(t, h.svc.DeleteInstallation(context.Background(), testProject, 7))

		var list paasv1beta1.GitHubInstallationList
		require.NoError(t, h.kube.List(context.Background(), &list))
		require.Empty(t, list.Items)
	})
	t.Run("refuses while a credential uses it", func(t *testing.T) {
		h := newGitHubHarness(t, linkedInstallation(testProject, 7, paasv1beta1.GitHubInstallationActive))
		h.finder.creds = []githubcred.Credential{{Credential: *githubAppCredential()}}

		err := h.svc.DeleteInstallation(context.Background(), testProject, 7)

		require.ErrorIs(t, err, application.ErrGitHubInstallationInUse)
	})
	t.Run("ignores a credential left behind in the Project it was moved from", func(t *testing.T) {
		h := newGitHubHarness(t, linkedInstallation(testProject, 7, paasv1beta1.GitHubInstallationActive))
		stale := githubAppCredential()
		stale.Labels[paasv1beta1.LabelProjectID] = "proj-other"
		h.finder.creds = []githubcred.Credential{{Credential: *stale}}

		require.NoError(t, h.svc.DeleteInstallation(context.Background(), testProject, 7))
	})
	t.Run("another project's installation looks missing", func(t *testing.T) {
		h := newGitHubHarness(t, linkedInstallation("proj-other", 7, paasv1beta1.GitHubInstallationActive))

		err := h.svc.DeleteInstallation(context.Background(), testProject, 7)

		require.ErrorIs(t, err, application.ErrGitHubInstallationNotFound)
	})
	t.Run("a credential lookup failure never unlinks", func(t *testing.T) {
		h := newGitHubHarness(t, linkedInstallation(testProject, 7, paasv1beta1.GitHubInstallationActive))
		h.finder.err = errors.New("cluster down")

		require.Error(t, h.svc.DeleteInstallation(context.Background(), testProject, 7))

		var list paasv1beta1.GitHubInstallationList
		require.NoError(t, h.kube.List(context.Background(), &list))
		require.Len(t, list.Items, 1)
	})
}

// --- repositories ---

func TestGitHubAppService_ListRepositories(t *testing.T) {
	t.Run("lists what the installation reaches", func(t *testing.T) {
		h := newGitHubHarness(t, linkedInstallation(testProject, 7, paasv1beta1.GitHubInstallationActive))

		repos, err := h.svc.ListRepositories(context.Background(), testProject, 7)

		require.NoError(t, err)
		require.Equal(t, h.api.repos, repos)
	})
	t.Run("a suspended installation is unavailable without calling GitHub", func(t *testing.T) {
		h := newGitHubHarness(t, linkedInstallation(testProject, 7, paasv1beta1.GitHubInstallationSuspended))
		h.api.listErr = errors.New("must not be called")

		_, err := h.svc.ListRepositories(context.Background(), testProject, 7)

		require.ErrorIs(t, err, application.ErrGitHubInstallationUnavailable)
	})
	t.Run("an uninstalled installation is unavailable", func(t *testing.T) {
		h := newGitHubHarness(t, linkedInstallation(testProject, 7, paasv1beta1.GitHubInstallationActive))
		h.api.listErr = githubapp.ErrInstallationNotFound

		_, err := h.svc.ListRepositories(context.Background(), testProject, 7)

		require.ErrorIs(t, err, application.ErrGitHubInstallationUnavailable)
	})
}

func TestGitHubAppService_ResolveRepository(t *testing.T) {
	h := newGitHubHarness(t, linkedInstallation(testProject, 7, paasv1beta1.GitHubInstallationActive))

	name, err := h.svc.ResolveRepository(context.Background(), testProject, 7, 99)
	require.NoError(t, err)
	require.Equal(t, "acme/web", name)

	_, err = h.svc.ResolveRepository(context.Background(), testProject, 7, 12345)
	require.ErrorIs(t, err, application.ErrInvalidArgument)
}

// --- MintToken ---

func TestGitHubAppService_MintToken_MintsForTheCredentialsRepositoryOnly(t *testing.T) {
	h := newGitHubHarness(t, linkedInstallation(testProject, 7, paasv1beta1.GitHubInstallationActive))

	tok, err := h.svc.MintToken(context.Background(), testProject, githubAppCredential())

	require.NoError(t, err)
	require.Equal(t, "ghs_tok", tok.Value)
	require.EqualValues(t, 7, h.api.gotMintInstallation)
	require.EqualValues(t, 99, h.api.gotMintRepository)
}

func TestGitHubAppService_MintToken_Refusals(t *testing.T) {
	t.Run("installation linked to another project", func(t *testing.T) {
		// Arrange: defense in depth for a credential that names a foreign installation.
		h := newGitHubHarness(t, linkedInstallation("proj-other", 7, paasv1beta1.GitHubInstallationActive))

		_, err := h.svc.MintToken(context.Background(), testProject, githubAppCredential())

		require.ErrorIs(t, err, application.ErrGitHubInstallationNotFound)
		require.Zero(t, h.api.gotMintInstallation, "no token may be minted for another project's installation")
	})
	t.Run("suspended installation", func(t *testing.T) {
		h := newGitHubHarness(t, linkedInstallation(testProject, 7, paasv1beta1.GitHubInstallationSuspended))

		_, err := h.svc.MintToken(context.Background(), testProject, githubAppCredential())

		require.ErrorIs(t, err, application.ErrGitHubInstallationUnavailable)
	})
	t.Run("repository removed from the installation", func(t *testing.T) {
		h := newGitHubHarness(t, linkedInstallation(testProject, 7, paasv1beta1.GitHubInstallationActive))
		h.api.mintErr = githubapp.ErrRepositoryUnavailable

		_, err := h.svc.MintToken(context.Background(), testProject, githubAppCredential())

		require.ErrorIs(t, err, application.ErrGitHubInstallationUnavailable)
	})
	t.Run("github outage is retryable", func(t *testing.T) {
		h := newGitHubHarness(t, linkedInstallation(testProject, 7, paasv1beta1.GitHubInstallationActive))
		h.api.mintErr = errors.New("502")

		_, err := h.svc.MintToken(context.Background(), testProject, githubAppCredential())

		require.ErrorIs(t, err, application.ErrGitHubTemporarilyUnavailable)
	})
	t.Run("not a github-app credential", func(t *testing.T) {
		h := newGitHubHarness(t)

		_, err := h.svc.MintToken(context.Background(), testProject, existingGitCredential(testGitCredentialID))

		require.ErrorIs(t, err, application.ErrInvalidArgument)
	})
}

func TestGitHubAppService_UnlinkProject_RemovesOnlyThatProjectsInstallations(t *testing.T) {
	// Arrange: two installations of the project (one still used by a credential) and one of another project.
	h := newGitHubHarness(t,
		linkedInstallation(testProject, 7, paasv1beta1.GitHubInstallationActive),
		linkedInstallation(testProject, 8, paasv1beta1.GitHubInstallationSuspended),
		linkedInstallation("proj-other", 9, paasv1beta1.GitHubInstallationActive))
	h.finder.creds = []githubcred.Credential{{Credential: *githubAppCredential()}}

	// Act
	err := h.svc.UnlinkProject(context.Background(), testProject)
	again := h.svc.UnlinkProject(context.Background(), testProject)

	// Assert
	require.NoError(t, err)
	require.NoError(t, again, "idempotent")
	var list paasv1beta1.GitHubInstallationList
	require.NoError(t, h.kube.List(context.Background(), &list))
	require.Len(t, list.Items, 1)
	require.Equal(t, int64(9), list.Items[0].Spec.InstallationID)
}
