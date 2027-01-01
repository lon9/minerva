// Package githubapp is the GitHub App client of ADR-0121: it signs the App JWT,
// mints installation tokens narrowed to one repository, and checks through the
// installing user's OAuth token that the user really has access to an
// installation before it is bound to a Project. Only github.com is supported.
package githubapp

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	defaultAPIBase = "https://api.github.com"
	defaultWebBase = "https://github.com"

	httpTimeout      = 15 * time.Second
	maxResponseBytes = 4 << 20
	// appJWTLifetime is below GitHub's 10 minute limit; the issue time is backdated
	// to absorb clock drift as GitHub recommends.
	appJWTLifetime = 9 * time.Minute
	appJWTBackdate = 30 * time.Second

	apiVersion = "2022-11-28"
	// maxPages bounds a paginated listing so a hostile or buggy answer cannot loop.
	maxPages = 20
	perPage  = 100
)

var (
	// ErrInstallationNotFound means GitHub no longer knows the installation (uninstalled).
	ErrInstallationNotFound = errors.New("githubapp: installation not found")
	// ErrInstallationSuspended means the installation is suspended.
	ErrInstallationSuspended = errors.New("githubapp: installation is suspended")
	// ErrRepositoryUnavailable means the repository is not (or no longer) accessible to the installation.
	ErrRepositoryUnavailable = errors.New("githubapp: repository is not accessible to the installation")
	// ErrAppRejected means GitHub rejected the App's own credentials (a bad key or App ID).
	ErrAppRejected = errors.New("githubapp: GitHub rejected the App credentials")
	// ErrUserTokenRejected means the OAuth code could not be exchanged for a user token.
	ErrUserTokenRejected = errors.New("githubapp: GitHub rejected the OAuth code")
)

// Config is the App's registration. The values come from SecretResolver
// references at startup and are never stored (ADR-0121 Decision 2).
type Config struct {
	AppID        int64
	Slug         string
	ClientID     string
	ClientSecret string
	PrivateKey   *rsa.PrivateKey
	// APIBase and WebBase default to github.com; tests point them at httptest.
	APIBase string
	WebBase string
}

// Client talks to GitHub as the App.
type Client struct {
	cfg  Config
	http *http.Client
	now  func() time.Time
}

// New validates cfg and returns a Client.
func New(cfg Config) (*Client, error) {
	switch {
	case cfg.AppID <= 0:
		return nil, errors.New("githubapp: app id is required")
	case cfg.Slug == "":
		return nil, errors.New("githubapp: app slug is required")
	case cfg.ClientID == "" || cfg.ClientSecret == "":
		return nil, errors.New("githubapp: client id and client secret are required")
	case cfg.PrivateKey == nil:
		return nil, errors.New("githubapp: private key is required")
	}
	if cfg.APIBase == "" {
		cfg.APIBase = defaultAPIBase
	}
	if cfg.WebBase == "" {
		cfg.WebBase = defaultWebBase
	}
	cfg.APIBase = strings.TrimRight(cfg.APIBase, "/")
	cfg.WebBase = strings.TrimRight(cfg.WebBase, "/")
	return &Client{cfg: cfg, http: &http.Client{Timeout: httpTimeout}, now: time.Now}, nil
}

// ParsePrivateKey reads the PEM the App's "Generate a private key" button downloads.
func ParsePrivateKey(pem string) (*rsa.PrivateKey, error) {
	key, err := jwt.ParseRSAPrivateKeyFromPEM([]byte(pem))
	if err != nil {
		// The PEM is a secret, so the error text is not wrapped further.
		return nil, errors.New("githubapp: private key is not a valid RSA PEM")
	}
	return key, nil
}

// InstallURL is where the user installs the App; state comes back on the callback.
func (c *Client) InstallURL(state string) string {
	return c.cfg.WebBase + "/apps/" + url.PathEscape(c.cfg.Slug) + "/installations/new?state=" + url.QueryEscape(state)
}

func (c *Client) appJWT() (string, error) {
	now := c.now()
	claims := jwt.RegisteredClaims{
		Issuer:    strconv.FormatInt(c.cfg.AppID, 10),
		IssuedAt:  jwt.NewNumericDate(now.Add(-appJWTBackdate)),
		ExpiresAt: jwt.NewNumericDate(now.Add(appJWTLifetime)),
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(c.cfg.PrivateKey)
	if err != nil {
		return "", fmt.Errorf("githubapp: sign app jwt: %w", err)
	}
	return signed, nil
}

// do sends a request and decodes a JSON answer. A non-2xx answer is returned as *statusError.
func (c *Client) do(ctx context.Context, method, rawURL, bearer string, body io.Reader, contentType string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return fmt.Errorf("githubapp: build request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("githubapp: %s %s: %w", method, req.URL.Path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("githubapp: read %s: %w", req.URL.Path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &statusError{status: resp.StatusCode, path: req.URL.Path, message: apiMessage(raw)}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("githubapp: decode %s: %w", req.URL.Path, err)
	}
	return nil
}

type statusError struct {
	status  int
	path    string
	message string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("githubapp: %s answered %d: %s", e.path, e.status, e.message)
}

// apiMessage extracts GitHub's error message; it never contains a request secret.
func apiMessage(raw []byte) string {
	var m struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &m) != nil || m.Message == "" {
		return "no message"
	}
	return m.Message
}

// asStatus reports the HTTP status of a *statusError.
func asStatus(err error) (int, string, bool) {
	if se, ok := errors.AsType[*statusError](err); ok {
		return se.status, se.message, true
	}
	return 0, "", false
}
