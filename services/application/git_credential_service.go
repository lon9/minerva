package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/workloadid"
)

// GitCredentialService implements the Git credential operations (ADR-0121). The
// GitCredential CRD in the environment's Namespace holds the metadata and a
// Secret of the same name holds the values; nothing is stored anywhere else and
// no operation returns a value.
type GitCredentialService struct {
	client client.Client
	envs   *envensure.Ensurer
	newID  func() string
	// github resolves a github-app credential's repository; nil refuses that type.
	github GitHubRepositoryResolver
}

// GitHubRepositoryResolver confirms a repository is reachable by an installation
// linked to the Project and returns its full name (ADR-0121).
type GitHubRepositoryResolver interface {
	ResolveRepository(ctx context.Context, projectID string, installationID, repositoryID int64) (string, error)
}

// GitCredentialOption configures optional GitCredentialService collaborators.
type GitCredentialOption func(*GitCredentialService)

// WithGitHubRepositories enables github-app credentials.
func WithGitHubRepositories(r GitHubRepositoryResolver) GitCredentialOption {
	return func(s *GitCredentialService) { s.github = r }
}

// NewGitCredentialService wires a GitCredentialService over a Kubernetes client
// and Project Service's environment directory.
func NewGitCredentialService(c client.Client, envs envensure.Directory, opts ...GitCredentialOption) *GitCredentialService {
	s := &GitCredentialService{client: c, envs: envensure.New(c, envs), newID: func() string { return workloadid.New(workloadid.GitCredential) }}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// GitCredentialSecret is the write-only part of a credential. Which fields are
// set depends on the credential's type.
type GitCredentialSecret struct {
	Username      string
	Token         string
	SSHPrivateKey string
	KnownHosts    string
}

// secretData maps the values to the Secret keys the Build reads (ADR-0084).
func (s GitCredentialSecret) secretData(t paasv1beta1.GitCredentialType) map[string][]byte {
	if t == paasv1beta1.GitCredentialSSHKey {
		return map[string][]byte{
			paasv1beta1.GitSecretKeySSHKey:     []byte(s.SSHPrivateKey),
			paasv1beta1.GitSecretKeyKnownHosts: []byte(s.KnownHosts),
		}
	}
	return map[string][]byte{
		paasv1beta1.GitSecretKeyUsername: []byte(s.Username),
		paasv1beta1.GitSecretKeyToken:    []byte(s.Token),
	}
}

// GitCredentialCreateInput is the input of CreateGitCredential.
type GitCredentialCreateInput struct {
	ProjectID     string
	EnvironmentID string
	DisplayName   string
	Type          paasv1beta1.GitCredentialType
	Host          string
	Secret        GitCredentialSecret
	// GitHub is set for, and only for, a github-app credential.
	GitHub *GitHubRepositoryInput
}

// GitHubRepositoryInput names the repository of a github-app credential.
type GitHubRepositoryInput struct {
	InstallationID int64
	RepositoryID   int64
}

// CreateGitCredential stores a credential in the environment's Namespace. It
// returns *envensure.NamespaceNotReadyError (retryable) until the Orchestrator
// has created that Namespace. The CRD is written first so the Secret can be
// owned by it; if the Secret cannot be written the CRD is removed again, so a
// credential without values is never left behind.
func (s *GitCredentialService) CreateGitCredential(ctx context.Context, in GitCredentialCreateInput) (*paasv1beta1.GitCredential, error) {
	if err := validateGitCredentialInput(in); err != nil {
		return nil, err
	}
	var githubSpec *paasv1beta1.GitCredentialGitHub
	if in.Type == paasv1beta1.GitCredentialGitHubApp {
		var err error
		if githubSpec, err = s.resolveGitHub(ctx, in); err != nil {
			return nil, err
		}
		in.Host = paasv1beta1.GitHubHost
	}
	if err := s.envs.Ensure(ctx, in.ProjectID, in.EnvironmentID); err != nil {
		return nil, err
	}
	namespace := paasv1beta1.NamespaceName(in.EnvironmentID)
	var existing paasv1beta1.GitCredentialList
	if err := s.client.List(ctx, &existing, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("application: list git credentials: %w", err)
	}
	if len(existing.Items) >= MaxGitCredentialsPerEnvironment {
		return nil, ErrTooManyGitCredentials
	}
	id := s.newID()
	labels := map[string]string{
		paasv1beta1.LabelProjectID:       in.ProjectID,
		paasv1beta1.LabelEnvironmentID:   in.EnvironmentID,
		paasv1beta1.LabelGitCredentialID: id,
	}
	spec := paasv1beta1.GitCredentialSpec{DisplayName: in.DisplayName, Type: in.Type, Host: in.Host, SecretRef: id}
	if githubSpec != nil {
		// A github-app credential stores no secret: its token is minted when a Build starts.
		spec.SecretRef = ""
		spec.GitHub = githubSpec
		labels[paasv1beta1.LabelGitHubInstallationID] = githubIDLabel(githubSpec.InstallationID)
		labels[paasv1beta1.LabelGitHubRepositoryID] = githubIDLabel(githubSpec.RepositoryID)
	}
	gc := &paasv1beta1.GitCredential{
		Name: id, Namespace: namespace, Labels: labels,
		Spec: spec,
	}
	if err := s.client.Create(ctx, gc); err != nil {
		return nil, fmt.Errorf("application: create git credential: %w", err)
	}
	if githubSpec != nil {
		return gc, nil
	}
	secret := &corev1.Secret{
		Name: gc.Spec.SecretRef, Namespace: namespace, Labels: map[string]string{paasv1beta1.LabelGitCredentialID: id},
		Type: corev1.SecretTypeOpaque,
		Data: in.Secret.secretData(in.Type),
	}
	if err := controllerutil.SetOwnerReference(gc, secret, s.client.Scheme()); err != nil {
		s.discard(ctx, gc)
		return nil, fmt.Errorf("application: own git credential secret: %w", err)
	}
	if err := s.client.Create(ctx, secret); err != nil {
		s.discard(ctx, gc)
		return nil, fmt.Errorf("application: create git credential secret: %w", err)
	}
	return gc, nil
}

// resolveGitHub confirms with GitHub, through the Project's linked installation,
// that the repository is reachable, and returns the spec to store.
func (s *GitCredentialService) resolveGitHub(ctx context.Context, in GitCredentialCreateInput) (*paasv1beta1.GitCredentialGitHub, error) {
	if s.github == nil {
		return nil, ErrGitHubNotConfigured
	}
	fullName, err := s.github.ResolveRepository(ctx, in.ProjectID, in.GitHub.InstallationID, in.GitHub.RepositoryID)
	if err != nil {
		return nil, err
	}
	return &paasv1beta1.GitCredentialGitHub{InstallationID: in.GitHub.InstallationID, RepositoryID: in.GitHub.RepositoryID, RepositoryFullName: fullName}, nil
}

// discard best-effort removes a half-created credential; the caller reports the
// original failure.
func (s *GitCredentialService) discard(ctx context.Context, gc *paasv1beta1.GitCredential) {
	// The caller's cancellation is the likeliest reason the Secret write failed, and
	// it must not stop the cleanup too.
	if err := s.client.Delete(context.WithoutCancel(ctx), gc); err != nil && !apierrors.IsNotFound(err) {
		slog.WarnContext(ctx, "application: remove half-created git credential", "git_credential_id", gc.Name, "error", err)
	}
}

// GetGitCredential returns one credential's metadata. An environment that
// belongs to another project is reported exactly like a missing credential.
func (s *GitCredentialService) GetGitCredential(ctx context.Context, projectID, environmentID, gitCredentialID string) (*paasv1beta1.GitCredential, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, err
	}
	if err := validateGitCredentialID(gitCredentialID); err != nil {
		return nil, err
	}
	if err := s.requireOwnedEnvironment(ctx, projectID, environmentID); err != nil {
		return nil, err
	}
	var gc paasv1beta1.GitCredential
	err := s.client.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(environmentID), Name: gitCredentialID}, &gc)
	if apierrors.IsNotFound(err) {
		return nil, ErrGitCredentialNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("application: get git credential %s: %w", gitCredentialID, err)
	}
	return &gc, nil
}

// ListGitCredentials pages through the environment's credentials in name order.
// An environment with no Environment CRD yet simply has none.
func (s *GitCredentialService) ListGitCredentials(ctx context.Context, projectID, environmentID string, pageSize int, pageToken string) ([]paasv1beta1.GitCredential, string, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, "", err
	}
	exists, err := s.envs.ListScope(ctx, projectID, environmentID)
	if err != nil {
		return nil, "", err
	}
	if !exists {
		return nil, "", nil
	}
	after, err := decodePageToken(pageToken)
	if err != nil {
		return nil, "", err
	}
	var list paasv1beta1.GitCredentialList
	if err := s.client.List(ctx, &list, client.InNamespace(paasv1beta1.NamespaceName(environmentID))); err != nil {
		return nil, "", fmt.Errorf("application: list git credentials: %w", err)
	}
	items := list.Items
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	start := sort.Search(len(items), func(i int) bool { return items[i].Name > after })
	items = items[start:]
	limit := apipage.Clamp(pageSize, defaultPageSize, maxPageSize)
	if len(items) <= limit {
		return items, "", nil
	}
	return items[:limit], encodePageToken(items[limit-1].Name), nil
}

// DeleteGitCredential removes the credential; its Secret goes with it through garbage collection. It refuses while an
// Application's autoBuild or a retained Build refers to the credential, because
// those would then fail on their next clone.
func (s *GitCredentialService) DeleteGitCredential(ctx context.Context, projectID, environmentID, gitCredentialID string) error {
	gc, err := s.GetGitCredential(ctx, projectID, environmentID, gitCredentialID)
	if err != nil {
		return err
	}
	inUse, err := s.inUse(ctx, gc.Namespace, gitCredentialID)
	if err != nil {
		return err
	}
	if inUse {
		return ErrGitCredentialInUse
	}
	// The Secret is owned by the CRD, so Kubernetes garbage collection removes it.
	// application-admin therefore holds no delete permission on Secrets.
	if err := s.client.Delete(ctx, gc); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("application: delete git credential %s: %w", gitCredentialID, err)
	}
	return nil
}

// inUse reports whether an Application's autoBuild or a Build names the credential.
func (s *GitCredentialService) inUse(ctx context.Context, namespace, gitCredentialID string) (bool, error) {
	var apps paasv1beta1.ApplicationList
	if err := s.client.List(ctx, &apps, client.InNamespace(namespace)); err != nil {
		return false, fmt.Errorf("application: list applications: %w", err)
	}
	for i := range apps.Items {
		if ab := apps.Items[i].Spec.AutoBuild; ab != nil && ab.CredentialRef == gitCredentialID {
			return true, nil
		}
	}
	var builds paasv1beta1.BuildList
	if err := s.client.List(ctx, &builds, client.InNamespace(namespace)); err != nil {
		return false, fmt.Errorf("application: list builds: %w", err)
	}
	for i := range builds.Items {
		if g := builds.Items[i].Spec.Source.Git; g != nil && g.CredentialRef == gitCredentialID {
			return true, nil
		}
	}
	return false, nil
}

// requireOwnedEnvironment checks the Environment CRD exists and belongs to the
// project, mapping both failures to ErrGitCredentialNotFound.
func (s *GitCredentialService) requireOwnedEnvironment(ctx context.Context, projectID, environmentID string) error {
	_, err := s.envs.Existing(ctx, projectID, environmentID)
	if errors.Is(err, envensure.ErrCRDMissing) || errors.Is(err, envensure.ErrProjectMismatch) {
		return ErrGitCredentialNotFound
	}
	return err
}
