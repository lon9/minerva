package build

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// ResolveGitURL returns the repository URL to clone. A given URL is returned as
// is. An empty URL is filled in when credentialRef names a GitHub App credential
// (ADR-0121), which already selects exactly one repository; for any other
// credential the URL stays required. With neither, "" is returned and the
// caller's own validation reports the missing URL.
func ResolveGitURL(ctx context.Context, c client.Reader, environmentID, credentialRef, repoURL string) (string, error) {
	if repoURL != "" || credentialRef == "" {
		return repoURL, nil
	}
	var gc paasv1beta1.GitCredential
	err := c.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(environmentID), Name: credentialRef}, &gc)
	if apierrors.IsNotFound(err) {
		return "", ErrGitCredentialNotFound
	}
	if err != nil {
		return "", fmt.Errorf("build: get git credential %s: %w", credentialRef, err)
	}
	if gc.Spec.Type != paasv1beta1.GitCredentialGitHubApp || gc.Spec.GitHub == nil || gc.Spec.GitHub.RepositoryFullName == "" {
		return "", invalidArgument("url is required unless credential_ref is a GitHub App credential")
	}
	return "https://" + gc.Spec.Host + "/" + gc.Spec.GitHub.RepositoryFullName + ".git", nil
}
