package auth

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// RevokeToken calls revocationURL (Hydra's public "/oauth2/revoke",
// RFC 7009) to invalidate token, identifying the CLI's public OAuth2 client
// via clientID (no client_secret - it's a public client, ADR-0018). Used by
// `minerva auth revoke` (design doc 4.2 章) before deleting the local
// credentials.json entry, so a revoked refresh_token can't keep minting
// access tokens even if the local file were somehow reused.
func RevokeToken(ctx context.Context, revocationURL, clientID, token string) error {
	body := url.Values{
		"token":     {token},
		"client_id": {clientID},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, revocationURL, strings.NewReader(body.Encode()))
	if err != nil {
		return fmt.Errorf("auth: build revoke request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("auth: revoke token: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("auth: revoke token: unexpected status %d", resp.StatusCode)
	}
	return nil
}
