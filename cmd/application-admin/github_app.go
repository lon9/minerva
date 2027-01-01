package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/lon9/minerva/pkg/githubapp"
	"github.com/lon9/minerva/pkg/secretref"
)

// githubAppConfig registers the platform's GitHub App with application-admin
// (ADR-0121 Decision 2). The App id, slug and client id are public; the client
// secret and the private key are SecretResolver references (env:/file:), so no
// secret value sits in the configuration, the database or an API.
type githubAppConfig struct {
	AppID                  int64
	Slug                   string
	ClientID               string
	ClientSecretRef        string
	PrivateKeyRef          string
	InstallationsNamespace string
}

// loadGitHubAppConfig reads the settings. Unset means the GitHub App is off (nil)
// and only plain Git credentials work; a partial setting is an error so a typo
// cannot silently turn it off.
func loadGitHubAppConfig(getenv func(string) string) (*githubAppConfig, error) {
	const prefix = "APPLICATION_ADMIN_GITHUB_APP_"
	keys := []string{"ID", "SLUG", "CLIENT_ID", "CLIENT_SECRET_REF", "PRIVATE_KEY_REF", "NAMESPACE"}
	values := make(map[string]string, len(keys))
	var set int
	var missing []string
	for _, k := range keys {
		if v := getenv(prefix + k); v != "" {
			values[k] = v
			set++
		} else {
			missing = append(missing, prefix+k)
		}
	}
	switch set {
	case 0:
		return nil, nil
	case len(keys):
	default:
		return nil, fmt.Errorf("application-admin: GitHub App settings are all-or-nothing: %s is required", strings.Join(missing, ", "))
	}
	appID, err := strconv.ParseInt(values["ID"], 10, 64)
	if err != nil || appID <= 0 {
		return nil, fmt.Errorf("application-admin: %sID %q must be a positive integer", prefix, values["ID"])
	}
	if errs := validation.IsDNS1123Label(values["NAMESPACE"]); len(errs) > 0 {
		return nil, fmt.Errorf("application-admin: %sNAMESPACE %q must be a Namespace name: %s", prefix, values["NAMESPACE"], errs[0])
	}
	return &githubAppConfig{
		AppID: appID, Slug: values["SLUG"], ClientID: values["CLIENT_ID"],
		ClientSecretRef: values["CLIENT_SECRET_REF"], PrivateKeyRef: values["PRIVATE_KEY_REF"],
		InstallationsNamespace: values["NAMESPACE"],
	}, nil
}

// newGitHubAppClient resolves the secret references and builds the GitHub client. A
// reference that does not resolve fails startup, never a later request.
func newGitHubAppClient(ctx context.Context, cfg *githubAppConfig, resolver *secretref.Resolver) (*githubapp.Client, string, error) {
	clientSecret, err := resolver.Resolve(ctx, cfg.ClientSecretRef)
	if err != nil {
		return nil, "", fmt.Errorf("application-admin: GitHub App client secret: %w", err)
	}
	pem, err := resolver.Resolve(ctx, cfg.PrivateKeyRef)
	if err != nil {
		return nil, "", fmt.Errorf("application-admin: GitHub App private key: %w", err)
	}
	key, err := githubapp.ParsePrivateKey(pem)
	if err != nil {
		return nil, "", fmt.Errorf("application-admin: GitHub App private key: %w", err)
	}
	c, err := githubapp.New(githubapp.Config{AppID: cfg.AppID, Slug: cfg.Slug, ClientID: cfg.ClientID, ClientSecret: clientSecret, PrivateKey: key})
	if err != nil {
		return nil, "", fmt.Errorf("application-admin: %w", err)
	}
	return c, clientSecret, nil
}
