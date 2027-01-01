package githubapp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Token is a short-lived installation token.
type Token struct {
	Value     string
	ExpiresAt time.Time
}

// Installation is the metadata of one App installation.
type Installation struct {
	ID                  int64
	AccountLogin        string
	AccountType         string
	RepositorySelection string
	Suspended           bool
}

// Repository is a repository an installation can reach.
type Repository struct {
	ID       int64
	FullName string
	Private  bool
}

// MintInstallationToken issues a token that reads the contents of exactly one
// repository (ADR-0121 Decision 4). GitHub refuses it when the repository was
// removed from the installation, which is what makes a stale GitCredential fail.
func (c *Client) MintInstallationToken(ctx context.Context, installationID, repositoryID int64) (Token, error) {
	body, err := json.Marshal(map[string]any{
		"repository_ids": []int64{repositoryID},
		"permissions":    map[string]string{"contents": "read"},
	})
	if err != nil {
		return Token{}, fmt.Errorf("githubapp: encode token request: %w", err)
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := c.asApp(ctx, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", installationID), bytes.NewReader(body), &out); err != nil {
		return Token{}, classifyInstallationError(err)
	}
	if out.Token == "" {
		return Token{}, fmt.Errorf("githubapp: GitHub returned an empty installation token")
	}
	return Token{Value: out.Token, ExpiresAt: out.ExpiresAt}, nil
}

// GetInstallation reads one installation.
func (c *Client) GetInstallation(ctx context.Context, installationID int64) (Installation, error) {
	var out installationJSON
	if err := c.asApp(ctx, http.MethodGet, fmt.Sprintf("/app/installations/%d", installationID), nil, &out); err != nil {
		return Installation{}, classifyInstallationError(err)
	}
	return out.toInstallation(), nil
}

// ListInstallationRepositories lists the repositories the installation can reach,
// using a metadata-only token so the listing never holds contents access.
func (c *Client) ListInstallationRepositories(ctx context.Context, installationID int64) ([]Repository, error) {
	body, err := json.Marshal(map[string]any{"permissions": map[string]string{"metadata": "read"}})
	if err != nil {
		return nil, fmt.Errorf("githubapp: encode token request: %w", err)
	}
	var tok struct {
		Token string `json:"token"`
	}
	if err := c.asApp(ctx, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", installationID), bytes.NewReader(body), &tok); err != nil {
		return nil, classifyInstallationError(err)
	}
	var repos []Repository
	for page := 1; page <= maxPages; page++ {
		var out struct {
			Repositories []struct {
				ID       int64  `json:"id"`
				FullName string `json:"full_name"`
				Private  bool   `json:"private"`
			} `json:"repositories"`
		}
		path := fmt.Sprintf("/installation/repositories?per_page=%d&page=%d", perPage, page)
		if err := c.do(ctx, http.MethodGet, c.cfg.APIBase+path, tok.Token, nil, "", &out); err != nil {
			return nil, classifyInstallationError(err)
		}
		for _, r := range out.Repositories {
			repos = append(repos, Repository{ID: r.ID, FullName: r.FullName, Private: r.Private})
		}
		if len(out.Repositories) < perPage {
			break
		}
	}
	return repos, nil
}

type installationJSON struct {
	ID      int64 `json:"id"`
	Account struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"account"`
	RepositorySelection string     `json:"repository_selection"`
	SuspendedAt         *time.Time `json:"suspended_at"`
}

func (i installationJSON) toInstallation() Installation {
	return Installation{
		ID: i.ID, AccountLogin: i.Account.Login, AccountType: i.Account.Type,
		RepositorySelection: i.RepositorySelection, Suspended: i.SuspendedAt != nil,
	}
}

func (c *Client) asApp(ctx context.Context, method, path string, body *bytes.Reader, out any) error {
	token, err := c.appJWT()
	if err != nil {
		return err
	}
	if body == nil {
		return c.do(ctx, method, c.cfg.APIBase+path, token, nil, "", out)
	}
	return c.do(ctx, method, c.cfg.APIBase+path, token, body, "application/json", out)
}

// classifyInstallationError maps GitHub's answers to the sentinel errors callers
// decide on; anything else (429, 5xx, network) stays a plain, retryable error.
func classifyInstallationError(err error) error {
	status, message, ok := asStatus(err)
	if !ok {
		return err
	}
	switch status {
	case http.StatusUnauthorized:
		return fmt.Errorf("%w: %s", ErrAppRejected, message)
	case http.StatusNotFound:
		return fmt.Errorf("%w: %s", ErrInstallationNotFound, message)
	case http.StatusForbidden:
		if strings.Contains(strings.ToLower(message), "suspended") {
			return fmt.Errorf("%w: %s", ErrInstallationSuspended, message)
		}
		return err
	case http.StatusUnprocessableEntity:
		return fmt.Errorf("%w: %s", ErrRepositoryUnavailable, message)
	}
	return err
}

// ExchangeOAuthCode trades the code GitHub appended to the installation callback
// for the installing user's token. The token is only used to check access and
// must be discarded by the caller.
func (c *Client) ExchangeOAuthCode(ctx context.Context, code string) (string, error) {
	form := url.Values{
		"client_id": {c.cfg.ClientID}, "client_secret": {c.cfg.ClientSecret}, "code": {code},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.WebBase+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("githubapp: build oauth request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("githubapp: exchange oauth code: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return "", fmt.Errorf("githubapp: exchange oauth code: GitHub answered %d", resp.StatusCode)
	}
	var out struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&out); err != nil {
		return "", fmt.Errorf("githubapp: decode oauth answer: %w", err)
	}
	if out.AccessToken == "" {
		// GitHub answers 200 with {"error": "bad_verification_code"}; the code itself is not echoed.
		return "", fmt.Errorf("%w: %s", ErrUserTokenRejected, out.Error)
	}
	return out.AccessToken, nil
}

// UserHasInstallation reports whether the user the token belongs to can access
// the installation, by paging GET /user/installations (ADR-0121 Decision 3).
func (c *Client) UserHasInstallation(ctx context.Context, userToken string, installationID int64) (bool, error) {
	for page := 1; page <= maxPages; page++ {
		var out struct {
			Installations []struct {
				ID int64 `json:"id"`
			} `json:"installations"`
		}
		path := "/user/installations?per_page=" + strconv.Itoa(perPage) + "&page=" + strconv.Itoa(page)
		if err := c.do(ctx, http.MethodGet, c.cfg.APIBase+path, userToken, nil, "", &out); err != nil {
			return false, err
		}
		for _, i := range out.Installations {
			if i.ID == installationID {
				return true, nil
			}
		}
		if len(out.Installations) < perPage {
			break
		}
	}
	return false, nil
}
