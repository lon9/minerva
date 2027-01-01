package workloadidentity

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const (
	jwtBearerGrantType = "urn:ietf:params:oauth:grant-type:jwt-bearer"
	// errJTIKnown is the OAuth error code Hydra (fosite) returns when an
	// assertion's jti was already used.
	errJTIKnown = "jti_known"
)

// HydraExchanger performs the RFC 7523 JWT Bearer grant against Hydra's
// public token endpoint (ADR-0067). IAM authenticates as a confidential
// client; the resulting token's principal is resolved by Hydra's token hook
// from the trusted subject, so serviceAccountID is not sent on the wire.
//
// audience is the aud requested for the issued access token. Without it Hydra
// copies the assertion's aud (Hydra's own token URL, which RFC 7523 requires
// there), and the gateway rejects the result; the client must be allowed it.
type HydraExchanger struct {
	client       *http.Client
	publicURL    string
	clientID     string
	clientSecret string
	audience     string
}

func NewHydraExchanger(client *http.Client, publicURL, clientID, clientSecret, audience string) *HydraExchanger {
	return &HydraExchanger{client: client, publicURL: strings.TrimRight(publicURL, "/"), clientID: clientID, clientSecret: clientSecret, audience: audience}
}

func (e *HydraExchanger) Exchange(ctx context.Context, assertion, _ string) (AccessToken, error) {
	form := url.Values{"grant_type": {jwtBearerGrantType}, "assertion": {assertion}, "audience": {e.audience}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.publicURL+"/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return AccessToken{}, fmt.Errorf("workloadidentity: build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(url.QueryEscape(e.clientID), url.QueryEscape(e.clientSecret))

	resp, err := e.client.Do(req)
	if err != nil {
		return AccessToken{}, fmt.Errorf("workloadidentity: token request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		var oauthErr struct {
			Error string `json:"error"`
		}
		// Hydra remembers each assertion's jti and refuses a second use. That is
		// the caller reusing a projected token, not an outage, so report it as
		// an authentication failure rather than a retryable upstream error.
		if resp.StatusCode == http.StatusBadRequest && json.Unmarshal(raw, &oauthErr) == nil && oauthErr.Error == errJTIKnown {
			return AccessToken{}, fmt.Errorf("%w: assertion already used", ErrUnauthenticated)
		}
		return AccessToken{}, fmt.Errorf("workloadidentity: token request: unexpected status %d", resp.StatusCode)
	}

	var body struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return AccessToken{}, fmt.Errorf("workloadidentity: decode token response: %w", err)
	}
	if body.AccessToken == "" {
		return AccessToken{}, fmt.Errorf("workloadidentity: token response has no access_token")
	}
	return AccessToken{Value: body.AccessToken, ExpiresInSeconds: body.ExpiresIn}, nil
}
