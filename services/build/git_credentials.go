package build

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"regexp"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	reasonGitCredentialNotFound = "GitCredentialNotFound"
	reasonGitCredentialInvalid  = "GitCredentialInvalid"

	// reasonGitHubInstallationUnavailable is a github-app credential whose token cannot be
	// minted for a reason a retry does not fix (ADR-0121): the installation is suspended or
	// uninstalled, the repository was removed from it, or the App is not configured.
	reasonGitHubInstallationUnavailable = "GitHubInstallationUnavailable"
)

// GitHubTokenMinter issues the token a github-app GitCredential clones with
// (ADR-0121 Decision 4). The implementation calls Application Service, the only
// holder of the App's private key.
type GitHubTokenMinter interface {
	// MintGitHubToken returns a token for the credential. A failure that retrying
	// does not fix is returned as *GitHubTokenUnavailableError; any other error is
	// retried.
	MintGitHubToken(ctx context.Context, projectID, environmentID, gitCredentialID string) (string, error)
}

// GitHubTokenUnavailableError means no token can be minted until someone fixes
// the installation or the credential. It fails the Build.
type GitHubTokenUnavailableError struct{ Message string }

func (e *GitHubTokenUnavailableError) Error() string { return e.Message }

// requiredGitSecretKeys are the keys each credential type must hold. Only these
// are copied for a Build, so nothing else stored in the Secret can reach a Pod.
var requiredGitSecretKeys = map[paasv1beta1.GitCredentialType][]string{
	paasv1beta1.GitCredentialHTTPSToken: {paasv1beta1.GitSecretKeyUsername, paasv1beta1.GitSecretKeyToken},
	paasv1beta1.GitCredentialSSHKey:     {paasv1beta1.GitSecretKeySSHKey, paasv1beta1.GitSecretKeyKnownHosts},
}

// gitCredentialUnusable is a credential problem that no retry fixes: the Build
// fails with reason and message instead of being requeued.
type gitCredentialUnusable struct{ reason, message string }

func (e *gitCredentialUnusable) Error() string { return e.message }

// gitCredential is a Build's credential, resolved and checked, ready to copy.
type gitCredential struct {
	credentialType paasv1beta1.GitCredentialType
	values         map[string][]byte
	// mintFor is set for a github-app credential, which has no stored values: its
	// token is minted by mintGitHubToken just before the Pod is created, because the
	// token lives for an hour and the Build may have waited in the queue.
	mintFor string
}

// loadGitCredential resolves the Build's credentialRef to the credential's type
// and secret values. It returns *gitCredentialUnusable when the credential is
// missing, incomplete, or names a different host than the Build's URL: the
// host check keeps a credential from being sent to a host its owner did not
// name. A Build without a credentialRef returns nil.
func (r *BuildReconciler) loadGitCredential(ctx context.Context, b *paasv1beta1.Build) (*gitCredential, error) {
	ref := b.Spec.Source.Git.CredentialRef
	if ref == "" {
		return nil, nil
	}
	var gc paasv1beta1.GitCredential
	// Read around the cache, like the Secrets: a cached Get would start a
	// GitCredential informer (list/watch RBAC) and could act on a stale host.
	err := r.secretReader().Get(ctx, client.ObjectKey{Namespace: b.Namespace, Name: ref}, &gc)
	if apierrors.IsNotFound(err) {
		return nil, &gitCredentialUnusable{reasonGitCredentialNotFound, fmt.Sprintf("GitCredential %q does not exist", ref)}
	}
	if err != nil {
		return nil, fmt.Errorf("get git credential %s: %w", ref, err)
	}
	if u, perr := url.Parse(b.Spec.Source.Git.URL); perr != nil || !strings.EqualFold(u.Hostname(), gc.Spec.Host) {
		return nil, &gitCredentialUnusable{reasonGitCredentialInvalid, fmt.Sprintf("GitCredential %q is only for host %q", ref, gc.Spec.Host)}
	}
	if gc.Spec.Type == paasv1beta1.GitCredentialGitHubApp {
		// The clone step sees an ordinary https-token credential: username and token.
		return &gitCredential{credentialType: paasv1beta1.GitCredentialHTTPSToken, mintFor: ref}, nil
	}
	var secret corev1.Secret
	err = r.secretReader().Get(ctx, client.ObjectKey{Namespace: b.Namespace, Name: gc.Spec.SecretRef}, &secret)
	if apierrors.IsNotFound(err) {
		return nil, &gitCredentialUnusable{reasonGitCredentialInvalid, fmt.Sprintf("the Secret of GitCredential %q does not exist", ref)}
	}
	if err != nil {
		return nil, fmt.Errorf("get git credential secret: %w", err)
	}
	values := make(map[string][]byte)
	for _, key := range requiredGitSecretKeys[gc.Spec.Type] {
		if len(secret.Data[key]) == 0 {
			return nil, &gitCredentialUnusable{reasonGitCredentialInvalid, fmt.Sprintf("the Secret of GitCredential %q has no %q", ref, key)}
		}
		values[key] = secret.Data[key]
	}
	return &gitCredential{credentialType: gc.Spec.Type, values: values}, nil
}

// mintGitHubToken fills in the values of a github-app credential. It does nothing
// for other credentials. The token is minted for exactly the Build's Project and
// Environment, so a credential cannot be used from another Project's Build.
func (r *BuildReconciler) mintGitHubToken(ctx context.Context, b *paasv1beta1.Build, cred *gitCredential) error {
	if cred == nil || cred.mintFor == "" {
		return nil
	}
	if r.GitHubTokens == nil {
		return &gitCredentialUnusable{reasonGitHubInstallationUnavailable, "GitHub App credentials are not enabled on this platform"}
	}
	token, err := r.GitHubTokens.MintGitHubToken(ctx, b.Labels[paasv1beta1.LabelProjectID], b.Labels[paasv1beta1.LabelEnvironmentID], cred.mintFor)
	if unavailable, ok := errors.AsType[*GitHubTokenUnavailableError](err); ok {
		return &gitCredentialUnusable{reasonGitHubInstallationUnavailable, unavailable.Message}
	}
	if err != nil {
		return fmt.Errorf("mint github installation token: %w", err)
	}
	cred.values = map[string][]byte{
		paasv1beta1.GitSecretKeyUsername: []byte(paasv1beta1.GitHubTokenUsername),
		paasv1beta1.GitSecretKeyToken:    []byte(token),
	}
	return nil
}

// ensureGitCredentialSecret copies the credential into a Secret owned by the
// Build, so it disappears with the Build and is mounted into the clone step
// only. A Secret of that name the Build does not own is never reused or
// overwritten.
func (r *BuildReconciler) ensureGitCredentialSecret(ctx context.Context, b *paasv1beta1.Build, cred *gitCredential) error {
	key := client.ObjectKey{Namespace: b.Namespace, Name: GitCredentialSecretName(b.Name)}
	var existing corev1.Secret
	err := r.secretReader().Get(ctx, key, &existing)
	switch {
	case err == nil:
		if !metav1.IsControlledBy(&existing, b) {
			return fmt.Errorf("git credential secret %s exists but is not owned by this build", key)
		}
		if reflect.DeepEqual(existing.Data, cred.values) {
			return nil
		}
		// The credential was rotated or revoked since the copy was made.
		updated := existing.DeepCopy()
		updated.Data = cred.values
		if err := r.Update(ctx, updated); err != nil {
			return fmt.Errorf("refresh git credential secret: %w", err)
		}
		return nil
	case !apierrors.IsNotFound(err):
		return fmt.Errorf("get git credential secret copy: %w", err)
	}
	secret := &corev1.Secret{Name: key.Name, Namespace: key.Namespace, Data: cred.values}
	if err := controllerutil.SetControllerReference(b, secret, r.Scheme); err != nil {
		return fmt.Errorf("own git credential secret: %w", err)
	}
	if err := r.Create(ctx, secret); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create git credential secret: %w", err)
	}
	return nil
}

// dropGitCredentialSecret deletes the Build's copy of the credential once the
// clone step has exited (or the Pod is over), so a plaintext key does not stay in
// the Namespace for as long as the Build is retained.
func (r *BuildReconciler) dropGitCredentialSecret(ctx context.Context, b *paasv1beta1.Build, pod *corev1.Pod) error {
	if b.Spec.Source.Git == nil || b.Spec.Source.Git.CredentialRef == "" || !initStepFinished(pod, containerClone) {
		return nil
	}
	secret := &corev1.Secret{Name: GitCredentialSecretName(b.Name), Namespace: b.Namespace}
	if err := r.Delete(ctx, secret); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete git credential secret copy: %w", err)
	}
	return nil
}

// initStepFinished reports whether the named init step has exited, or the whole
// Pod is over.
func initStepFinished(pod *corev1.Pod, step string) bool {
	if pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
		return true
	}
	for _, cs := range pod.Status.InitContainerStatuses {
		if cs.Name == step && cs.State.Terminated != nil {
			return true
		}
	}
	return false
}

// commitSHA is a full git object id as `git rev-parse HEAD` prints it.
var commitSHA = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// recordResolvedCommit stores the commit the clone step resolved to, read from
// its termination message, once the step has exited 0 (ADR-0084). Anything that
// is not a commit id is ignored: the message is only trusted for its shape.
func (r *BuildReconciler) recordResolvedCommit(ctx context.Context, b *paasv1beta1.Build, pod *corev1.Pod) error {
	if b.Status.ResolvedCommit != "" {
		return nil
	}
	for _, cs := range pod.Status.InitContainerStatuses {
		if cs.Name != containerClone || cs.State.Terminated == nil || cs.State.Terminated.ExitCode != 0 {
			continue
		}
		sha := strings.TrimSpace(cs.State.Terminated.Message)
		if !commitSHA.MatchString(sha) {
			return nil
		}
		updated := b.DeepCopy()
		updated.Status.ResolvedCommit = sha
		if err := r.Status().Update(ctx, updated); err != nil {
			return fmt.Errorf("record resolved commit: %w", err)
		}
		b.Status.ResolvedCommit = sha
		b.ResourceVersion = updated.ResourceVersion
		return nil
	}
	return nil
}
