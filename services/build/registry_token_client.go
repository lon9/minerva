package build

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// ErrPushNotGranted reports that the registry issued a token without the push
// action for the Build's repository, which is how it answers a missing
// registry.repositories.publisher binding (fail-closed). Failing here names the
// cause; otherwise the push container would only see an opaque 401.
var ErrPushNotGranted = errors.New("build: registry did not grant push")

const (
	registryTokenTimeout  = 10 * time.Second
	maxTokenResponseBytes = 64 << 10
	actionPush            = "push"
	// zot answers the HEAD that `crane push` sends first (blob and manifest
	// existence) as a read, so a push-only token fails with 401 before any
	// upload. Verified against a real zot (2026-10-03).
	actionPull = "pull"
)

// RegistryTokenClient is the PushTokenIssuer backed by registry-admin's Docker
// token endpoint, authenticating as build-controller with Basic credentials.
type RegistryTokenClient struct {
	TokenURL     string
	Service      string
	ClientID     string
	ClientSecret string
	// HTTPClient is nil for a client with a bounded timeout.
	HTTPClient *http.Client
}

var (
	_ PushTokenIssuer = (*RegistryTokenClient)(nil)
	_ PullTokenIssuer = (*RegistryTokenClient)(nil)
)

// IssuePushToken requests a token for exactly one repository, limited to the
// pull and push actions (pull only because zot needs it for push's HEAD checks).
func (c *RegistryTokenClient) IssuePushToken(ctx context.Context, projectID, repository string) (string, error) {
	name := projectID + "/" + repository
	token, err := c.issue(ctx, name, actionPull, actionPush)
	if err != nil {
		return "", err
	}
	granted, err := grantsAction(token, name, actionPush)
	if err != nil {
		return "", err
	}
	if !granted {
		return "", fmt.Errorf("%w: repository %s", ErrPushNotGranted, name)
	}
	return token, nil
}

// IssuePullToken requests a token limited to the pull action on exactly one
// repository. A token without the pull grant, which is how the registry answers
// a missing reader binding, is reported as ErrImageNotFound so the caller sees
// the same answer as for a repository that does not exist.
func (c *RegistryTokenClient) IssuePullToken(ctx context.Context, projectID, repository string) (string, error) {
	name := projectID + "/" + repository
	token, err := c.issue(ctx, name, actionPull)
	if err != nil {
		return "", err
	}
	granted, err := grantsAction(token, name, actionPull)
	if err != nil {
		return "", err
	}
	if !granted {
		return "", ErrImageNotFound
	}
	return token, nil
}

// issue asks the token endpoint for the given actions on one repository name.
func (c *RegistryTokenClient) issue(ctx context.Context, name string, actions ...string) (string, error) {
	if c == nil {
		return "", errors.New("registry token client is not configured")
	}
	query := url.Values{"service": {c.Service}, "scope": {"repository:" + name + ":" + strings.Join(actions, ",")}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.TokenURL+"?"+query.Encode(), nil)
	if err != nil {
		return "", fmt.Errorf("registry token request: %w", err)
	}
	req.SetBasicAuth(c.ClientID, c.ClientSecret)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("registry token request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("registry token endpoint returned %d", resp.StatusCode)
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxTokenResponseBytes)).Decode(&body); err != nil {
		return "", fmt.Errorf("decode registry token response: %w", err)
	}
	return body.Token, nil
}

func (c *RegistryTokenClient) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: registryTokenTimeout}
}

// grantsAction reads the token's access claim without verifying the signature
// (the registry does that when the token is used) to see whether action on name
// was granted.
func grantsAction(token, name, want string) (bool, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false, errors.New("registry returned a malformed token")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false, errors.New("registry returned a malformed token payload")
	}
	var claims struct {
		Access []struct {
			Type    string   `json:"type"`
			Name    string   `json:"name"`
			Actions []string `json:"actions"`
		} `json:"access"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return false, errors.New("registry returned a malformed token payload")
	}
	for _, a := range claims.Access {
		if a.Type != "repository" || a.Name != name {
			continue
		}
		if slices.Contains(a.Actions, want) {
			return true, nil
		}
	}
	return false, nil
}
