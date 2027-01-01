package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strconv"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/githubapp"
	"github.com/lon9/minerva/services/application/githubcred"
)

// GitHubAPI is the part of *githubapp.Client the service uses.
type GitHubAPI interface {
	InstallURL(state string) string
	ExchangeOAuthCode(ctx context.Context, code string) (string, error)
	UserHasInstallation(ctx context.Context, userToken string, installationID int64) (bool, error)
	GetInstallation(ctx context.Context, installationID int64) (githubapp.Installation, error)
	ListInstallationRepositories(ctx context.Context, installationID int64) ([]githubapp.Repository, error)
	MintInstallationToken(ctx context.Context, installationID, repositoryID int64) (githubapp.Token, error)
}

// GitHubStateSigner signs and verifies the installation round trip's state.
type GitHubStateSigner interface {
	Sign(projectID, principalID string) (string, error)
	Verify(state, principalID string) (githubapp.StatePayload, error)
}

// GitHubCredentialFinder finds the github-app credentials of an installation.
type GitHubCredentialFinder interface {
	ByInstallation(ctx context.Context, installationID int64) ([]githubcred.Credential, error)
}

// ProjectDeletionChecker reports whether a Project is deletion reserved.
type ProjectDeletionChecker interface {
	DeletionRequested(ctx context.Context, projectID string) (bool, error)
}

// GitHubAppOption configures a GitHubAppService.
type GitHubAppOption func(*GitHubAppService)

// WithDeletionCheck lets an installation linked to a deletion-reserved Project
// be linked to another one (ADR-0121). Without it such a link stays taken until
// the Project's deletion removes it.
func WithDeletionCheck(c ProjectDeletionChecker) GitHubAppOption {
	return func(s *GitHubAppService) { s.deletions = c }
}

// GitHubAppService links GitHub App installations to Projects and lists what
// they reach (ADR-0121). The GitHubInstallation CRDs live in one platform
// Namespace outside every tenant Namespace and hold no secret.
type GitHubAppService struct {
	kube        client.Client
	namespace   string
	api         GitHubAPI
	state       GitHubStateSigner
	credentials GitHubCredentialFinder
	deletions   ProjectDeletionChecker
}

// NewGitHubAppService wires a GitHubAppService. kube is the platform cluster's
// client and namespace the one GitHubInstallation objects are kept in.
func NewGitHubAppService(kube client.Client, namespace string, api GitHubAPI, state GitHubStateSigner, credentials GitHubCredentialFinder, opts ...GitHubAppOption) *GitHubAppService {
	s := &GitHubAppService{kube: kube, namespace: namespace, api: api, state: state, credentials: credentials}
	for _, o := range opts {
		o(s)
	}
	return s
}

// InstallURL returns the GitHub installation URL bound to the Project and caller.
func (s *GitHubAppService) InstallURL(_ context.Context, projectID, principalID string) (string, error) {
	if err := validateProjectID(projectID); err != nil {
		return "", err
	}
	state, err := s.state.Sign(projectID, principalID)
	if err != nil {
		return "", fmt.Errorf("application: sign github state: %w", err)
	}
	return s.api.InstallURL(state), nil
}

// CompleteInstallation links the installation GitHub redirected back with. It
// trusts nothing in the callback on its own: the state must be ours, unexpired
// and issued to this caller for this Project, and the user's OAuth code must
// prove that user can access the installation. The user token is dropped after.
//
// An installation linked to a deletion-reserved Project is moved to this one,
// and movedFrom names that Project so the caller can record the unlink there.
func (s *GitHubAppService) CompleteInstallation(ctx context.Context, projectID, principalID string, installationID int64, code, state string) (gi *paasv1beta1.GitHubInstallation, movedFrom string, err error) {
	info, err := s.verifyInstallation(ctx, projectID, principalID, installationID, code, state)
	if err != nil {
		return nil, "", err
	}
	gi = &paasv1beta1.GitHubInstallation{
		Name: paasv1beta1.GitHubInstallationName(installationID), Namespace: s.namespace,
		Labels: map[string]string{paasv1beta1.LabelProjectID: projectID},
		Spec: paasv1beta1.GitHubInstallationSpec{
			InstallationID: installationID, ProjectID: projectID, AccountLogin: info.AccountLogin,
			AccountType: info.AccountType, RepositorySelection: info.RepositorySelection, CreatedBy: principalID,
		},
		// The CRD has no status subresource, so the state is stored by the create itself and
		// the link never exists without one.
		Status: paasv1beta1.GitHubInstallationStatus{State: installationState(info)},
	}
	if err := s.kube.Create(ctx, gi); err != nil {
		if !apierrors.IsAlreadyExists(err) {
			return nil, "", fmt.Errorf("application: link github installation: %w", err)
		}
		return s.relink(ctx, gi)
	}
	return gi, "", nil
}

// verifyInstallation returns GitHub's view of an installation the caller has
// proven access to.
func (s *GitHubAppService) verifyInstallation(ctx context.Context, projectID, principalID string, installationID int64, code, state string) (githubapp.Installation, error) {
	var none githubapp.Installation
	if err := validateProjectID(projectID); err != nil {
		return none, err
	}
	if installationID <= 0 || code == "" || state == "" {
		return none, invalidArgument("installation_id, code and state are required")
	}
	payload, err := s.state.Verify(state, principalID)
	if err != nil || payload.ProjectID != projectID {
		return none, ErrGitHubStateInvalid
	}
	userToken, err := s.api.ExchangeOAuthCode(ctx, code)
	if errors.Is(err, githubapp.ErrUserTokenRejected) {
		return none, ErrGitHubInstallationForbidden
	}
	if err != nil {
		return none, s.githubError(ctx, err)
	}
	ok, err := s.api.UserHasInstallation(ctx, userToken, installationID)
	if err != nil {
		return none, s.githubError(ctx, err)
	}
	if !ok {
		return none, ErrGitHubInstallationForbidden
	}
	info, err := s.api.GetInstallation(ctx, installationID)
	if err != nil {
		return none, s.githubError(ctx, err)
	}
	return info, nil
}

// relink handles an installation that is already linked. Completing the same
// link twice is idempotent for the owning Project. Another Project gets it only
// while the owner is deletion reserved, since the owner can no longer unlink it
// (ADR-0090 masks its write permissions); anything else is refused.
func (s *GitHubAppService) relink(ctx context.Context, want *paasv1beta1.GitHubInstallation) (*paasv1beta1.GitHubInstallation, string, error) {
	gi, err := s.get(ctx, want.Spec.InstallationID)
	if err != nil {
		return nil, "", err
	}
	owner := gi.Spec.ProjectID
	if owner == want.Spec.ProjectID {
		return gi, "", nil
	}
	if s.deletions == nil {
		return nil, "", ErrGitHubInstallationTaken
	}
	requested, err := s.deletions.DeletionRequested(ctx, owner)
	if err != nil {
		return nil, "", fmt.Errorf("application: check the linked project of github installation %d: %w", want.Spec.InstallationID, err)
	}
	if !requested {
		return nil, "", ErrGitHubInstallationTaken
	}
	// The resourceVersion read above makes a concurrent move lose with a conflict.
	moved := gi.DeepCopy()
	moved.Labels = want.Labels
	moved.Spec = want.Spec
	moved.Status = want.Status
	if err := s.kube.Update(ctx, moved); err != nil {
		if apierrors.IsConflict(err) {
			return nil, "", ErrGitHubInstallationTaken
		}
		return nil, "", fmt.Errorf("application: move github installation %d: %w", want.Spec.InstallationID, err)
	}
	slog.InfoContext(ctx, "application: moved a github installation from a deletion-reserved project",
		"installation_id", want.Spec.InstallationID, "from_project_id", owner, "to_project_id", want.Spec.ProjectID)
	return moved, owner, nil
}

func installationState(info githubapp.Installation) paasv1beta1.GitHubInstallationState {
	if info.Suspended {
		return paasv1beta1.GitHubInstallationSuspended
	}
	return paasv1beta1.GitHubInstallationActive
}

// ListInstallations returns the Project's linked installations in id order.
func (s *GitHubAppService) ListInstallations(ctx context.Context, projectID string) ([]paasv1beta1.GitHubInstallation, error) {
	if err := validateProjectID(projectID); err != nil {
		return nil, err
	}
	var list paasv1beta1.GitHubInstallationList
	if err := s.kube.List(ctx, &list, client.InNamespace(s.namespace), client.MatchingLabels{paasv1beta1.LabelProjectID: projectID}); err != nil {
		return nil, fmt.Errorf("application: list github installations: %w", err)
	}
	items := list.Items
	sort.Slice(items, func(i, j int) bool { return items[i].Spec.InstallationID < items[j].Spec.InstallationID })
	return items, nil
}

// DeleteInstallation unlinks the installation unless a credential of the Project
// still uses it. A credential left in a Project the installation was moved from
// cannot mint a token any more, so it does not count.
func (s *GitHubAppService) DeleteInstallation(ctx context.Context, projectID string, installationID int64) error {
	gi, err := s.ownedInstallation(ctx, projectID, installationID)
	if err != nil {
		return err
	}
	used, err := s.credentials.ByInstallation(ctx, installationID)
	if err != nil {
		return fmt.Errorf("application: find credentials of github installation: %w", err)
	}
	if slices.ContainsFunc(used, func(c githubcred.Credential) bool {
		return c.Credential.Labels[paasv1beta1.LabelProjectID] == projectID
	}) {
		return ErrGitHubInstallationInUse
	}
	if err := s.kube.Delete(ctx, gi); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("application: unlink github installation: %w", err)
	}
	return nil
}

// UnlinkProject removes every installation the Project linked. It is the
// Project deletion cascade's cleanup, run after the Project's Environments (and
// the credentials in them) are gone, so unlike DeleteInstallation it does not
// check credential use. Idempotent.
func (s *GitHubAppService) UnlinkProject(ctx context.Context, projectID string) error {
	list, err := s.ListInstallations(ctx, projectID)
	if err != nil {
		return err
	}
	for i := range list {
		if err := s.kube.Delete(ctx, &list[i]); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("application: unlink github installation %d: %w", list[i].Spec.InstallationID, err)
		}
	}
	return nil
}

// ListRepositories lists what the linked installation reaches.
func (s *GitHubAppService) ListRepositories(ctx context.Context, projectID string, installationID int64) ([]githubapp.Repository, error) {
	gi, err := s.ownedInstallation(ctx, projectID, installationID)
	if err != nil {
		return nil, err
	}
	if gi.Status.State != paasv1beta1.GitHubInstallationActive {
		return nil, ErrGitHubInstallationUnavailable
	}
	repos, err := s.api.ListInstallationRepositories(ctx, installationID)
	if err != nil {
		return nil, s.githubError(ctx, err)
	}
	return repos, nil
}

// ResolveRepository returns the full name of a repository the Project's
// installation reaches. It is what lets a credential be created for a
// repository only if GitHub shows the installation can read it.
func (s *GitHubAppService) ResolveRepository(ctx context.Context, projectID string, installationID, repositoryID int64) (string, error) {
	repos, err := s.ListRepositories(ctx, projectID, installationID)
	if err != nil {
		return "", err
	}
	for _, r := range repos {
		if r.ID == repositoryID {
			return r.FullName, nil
		}
	}
	return "", invalidArgument("repository %d is not reachable by installation %d", repositoryID, installationID)
}

// MintToken issues a one-repository, read-only token for a github-app
// credential. The credential must be in the Project and its installation linked
// to that same Project and Active, in addition to GitHub's own check at minting.
func (s *GitHubAppService) MintToken(ctx context.Context, projectID string, gc *paasv1beta1.GitCredential) (githubapp.Token, error) {
	if gc.Spec.Type != paasv1beta1.GitCredentialGitHubApp || gc.Spec.GitHub == nil {
		return githubapp.Token{}, invalidArgument("the git credential is not a github-app credential")
	}
	gi, err := s.ownedInstallation(ctx, projectID, gc.Spec.GitHub.InstallationID)
	if err != nil {
		return githubapp.Token{}, err
	}
	if gi.Status.State != paasv1beta1.GitHubInstallationActive {
		return githubapp.Token{}, ErrGitHubInstallationUnavailable
	}
	tok, err := s.api.MintInstallationToken(ctx, gc.Spec.GitHub.InstallationID, gc.Spec.GitHub.RepositoryID)
	if err != nil {
		return githubapp.Token{}, s.githubError(ctx, err)
	}
	return tok, nil
}

// ownedInstallation returns the installation if it is linked to the Project. One
// linked to another Project is reported as missing.
func (s *GitHubAppService) ownedInstallation(ctx context.Context, projectID string, installationID int64) (*paasv1beta1.GitHubInstallation, error) {
	if err := validateProjectID(projectID); err != nil {
		return nil, err
	}
	if installationID <= 0 {
		return nil, invalidArgument("installation_id is required")
	}
	gi, err := s.get(ctx, installationID)
	if err != nil {
		return nil, err
	}
	if gi.Spec.ProjectID != projectID {
		return nil, ErrGitHubInstallationNotFound
	}
	return gi, nil
}

func (s *GitHubAppService) get(ctx context.Context, installationID int64) (*paasv1beta1.GitHubInstallation, error) {
	var gi paasv1beta1.GitHubInstallation
	key := client.ObjectKey{Namespace: s.namespace, Name: paasv1beta1.GitHubInstallationName(installationID)}
	err := s.kube.Get(ctx, key, &gi)
	if apierrors.IsNotFound(err) {
		return nil, ErrGitHubInstallationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("application: get github installation %d: %w", installationID, err)
	}
	return &gi, nil
}

// githubError maps a GitHub client failure to the sentinel the handler answers
// with. Anything unrecognised is retryable: GitHub's own 5xx and rate limits
// look like that, and a bad App key (ErrAppRejected) is the operator's to fix,
// so it is logged but also not the caller's fault.
func (s *GitHubAppService) githubError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, githubapp.ErrInstallationNotFound), errors.Is(err, githubapp.ErrInstallationSuspended), errors.Is(err, githubapp.ErrRepositoryUnavailable):
		return fmt.Errorf("%w: %v", ErrGitHubInstallationUnavailable, err)
	case errors.Is(err, githubapp.ErrAppRejected):
		slog.ErrorContext(ctx, "application: GitHub rejected the App credentials; check the App id and private key", "error", err)
	default:
		slog.WarnContext(ctx, "application: GitHub call failed", "error", err)
	}
	return ErrGitHubTemporarilyUnavailable
}

func validateProjectID(projectID string) error {
	if projectID == "" {
		return invalidArgument("project_id is required")
	}
	return nil
}

// githubIDLabel formats a GitHub id for a label value.
func githubIDLabel(id int64) string { return strconv.FormatInt(id, 10) }
