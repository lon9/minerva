package hydralogin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/lon9/minerva/pkg/safehttp"
)

const (
	githubWebURL = "https://github.com"
	githubAPIURL = "https://api.github.com"
	// githubScopes: read:user for /user, user:email for /user/emails.
	githubScopes = "read:user user:email"
)

// GitHubConfig configures the GitHub login provider (ADR-0120 Decision 1).
type GitHubConfig struct {
	ClientID     string
	ClientSecret string
	RedirectURL  string
	// BaseURL points at a GitHub Enterprise Server instance (web at BaseURL,
	// API at BaseURL/api/v3). Empty means github.com.
	BaseURL string
	// HTTPClient defaults to the strict safehttp client (honouring AllowInsecure).
	HTTPClient *http.Client
	// AllowInsecure permits http BaseURLs (development and tests only).
	AllowInsecure bool
}

// GitHubProvider implements Provider for GitHub's OAuth2 flow. GitHub is not
// OIDC: there is no ID token, so identity comes from the /user API.
type GitHubProvider struct {
	cfg    GitHubConfig
	client *http.Client
	webURL string
	apiURL string
}

// NewGitHubProvider validates cfg.
func NewGitHubProvider(cfg GitHubConfig) (*GitHubProvider, error) {
	if cfg.ClientID == "" || cfg.ClientSecret == "" || cfg.RedirectURL == "" {
		return nil, errors.New("hydralogin: github provider needs client_id, client_secret and redirect_url")
	}
	p := &GitHubProvider{cfg: cfg, webURL: githubWebURL, apiURL: githubAPIURL}
	if cfg.BaseURL != "" {
		if _, err := safehttp.CheckURL(cfg.BaseURL, cfg.AllowInsecure); err != nil {
			return nil, fmt.Errorf("github base_url: %w", err)
		}
		base := strings.TrimRight(cfg.BaseURL, "/")
		p.webURL, p.apiURL = base, base+"/api/v3"
	}
	p.client = cfg.HTTPClient
	if p.client == nil {
		p.client = safehttp.New(safehttp.Options{AllowInsecure: cfg.AllowInsecure})
	}
	return p, nil
}

// AuthCodeURL implements Provider. GitHub has no nonce; state guards CSRF.
// code_challenge is sent for PKCE, which GitHub honours and otherwise ignores.
func (p *GitHubProvider) AuthCodeURL(_ context.Context, req AuthRequest) (string, error) {
	q := url.Values{}
	q.Set("client_id", p.cfg.ClientID)
	q.Set("redirect_uri", p.cfg.RedirectURL)
	q.Set("scope", githubScopes)
	q.Set("state", req.State)
	q.Set("code_challenge", req.CodeChallenge)
	q.Set("code_challenge_method", "S256")
	return p.webURL + "/login/oauth/authorize?" + q.Encode(), nil
}

// Exchange implements Provider: code -> access token -> /user (numeric id as
// subject) and /user/emails (primary and verified only).
func (p *GitHubProvider) Exchange(ctx context.Context, code string, v ExchangeParams) (Identity, error) {
	token, err := p.accessToken(ctx, code, v.CodeVerifier)
	if err != nil {
		return Identity{}, err
	}
	var user struct {
		ID int64 `json:"id"`
	}
	if err := p.apiGet(ctx, token, "/user", &user); err != nil {
		return Identity{}, fmt.Errorf("hydralogin: github /user: %w", err)
	}
	if user.ID == 0 {
		return Identity{}, errors.New("hydralogin: github /user returned no id")
	}
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := p.apiGet(ctx, token, "/user/emails", &emails); err != nil {
		return Identity{}, fmt.Errorf("hydralogin: github /user/emails: %w", err)
	}
	id := Identity{Subject: strconv.FormatInt(user.ID, 10)}
	for _, e := range emails {
		if e.Primary && e.Verified {
			id.Email, id.EmailVerified = e.Email, true
			break
		}
	}
	return id, nil
}

func (p *GitHubProvider) accessToken(ctx context.Context, code, verifier string) (string, error) {
	form := url.Values{}
	form.Set("client_id", p.cfg.ClientID)
	form.Set("client_secret", p.cfg.ClientSecret)
	form.Set("code", code)
	form.Set("redirect_uri", p.cfg.RedirectURL)
	form.Set("code_verifier", verifier)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.webURL+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("hydralogin: build github token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("hydralogin: exchange github auth code: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("hydralogin: exchange github auth code: unexpected status %d", resp.StatusCode)
	}
	// GitHub reports a bad code as HTTP 200 with an "error" field.
	var body struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, safehttp.MaxResponseBytes)).Decode(&body); err != nil {
		return "", fmt.Errorf("hydralogin: decode github token response: %w", err)
	}
	if body.Error != "" {
		return "", fmt.Errorf("hydralogin: github token endpoint error %q", body.Error)
	}
	if body.AccessToken == "" {
		return "", errors.New("hydralogin: github token response missing access_token")
	}
	return body.AccessToken, nil
}

func (p *GitHubProvider) apiGet(ctx context.Context, token, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.apiURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, safehttp.MaxResponseBytes)).Decode(out)
}
