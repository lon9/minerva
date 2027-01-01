package hydralogin

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"time"

	"github.com/lon9/minerva/pkg/mcpaccess"
	"github.com/lon9/minerva/pkg/svcauth"
)

// LoginSessionRememberFor is how long Hydra remembers a browser's login
// session once LoginHandler accepts it (the `remember`/`remember_for`
// fields on Hydra's accept-login-request API), i.e. how long a page reload
// can silently resume via GetLoginRequest's skip=true instead of bouncing
// back through Google (web-console-design.md 5.1章 "Hydra側にセッションが
// あれば透過的に再認可される"; ADR-0015 "Hydra側のログインセッションが残り、
// 再アクセス時に無言で再認可される"). Matches refresh_token's TTL
// (deploy/dev/compose/hydra/hydra.yml) so the two silent-resume mechanisms - the
// refresh_token driving normal API calls, and Hydra's login session driving
// page-reload SSO - expire on the same horizon.
const LoginSessionRememberFor = 24 * time.Hour

// GatewayAudience is the single JWT audience every first-party client
// (Web Console, CLI) is registered as allowed to request, and that
// ConsentHandler in turn grants (design doc 7's "requested audience is
// granted as-is"). It must be kept equal to cmd/iam-authz's
// IAM_AUTHZ_JWT_AUDIENCE operational config, which is the value
// ForwardAuth validates an issued token's `aud` claim against - otherwise
// every login breaks the moment that env var is set to a real value
// (docs/todo/iam-implementation-todo.md "既知の重大な未解決課題").
const GatewayAudience = svcauth.GatewayAudience

// AuditIngestAudience is the dedicated JWT audience for the audit log
// writer's ingest RPC (ADR-0050 Decision 5). Only registered trusted system
// services get it added to their Hydra client's allowed audiences
// (TrustedSystemServiceService.Register), and cmd/audit-writer verifies
// exactly this value, so a token minted for the gateway is useless against
// the writer and a token minted for the writer is useless against IAM Admin.
// It must stay equal to pkg/auditlog.IngestAudience and cmd/audit-writer's
// default AUDIT_WRITER_JWT_AUDIENCE.
const AuditIngestAudience = "minerva-audit-ingest"

// HydraClient implements HydraAdmin by calling Ory Hydra's Admin API
// directly over HTTP (design doc 7). Hydra Admin API access is expected to
// be closed off at the network layer (K8s NetworkPolicy, design doc 7) to
// IAM Admin's own pod label, so no additional authentication is added here.
type HydraClient struct {
	// AdminURL is Hydra's Admin API base URL, e.g. "http://hydra-admin:4445".
	AdminURL string
	// HTTPClient defaults to http.DefaultClient when nil.
	HTTPClient *http.Client
}

func (c *HydraClient) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return http.DefaultClient
}

// GetLoginRequest calls Hydra's `GET /admin/oauth2/auth/requests/login` to
// confirm challenge is still a live login_challenge, and returns whether
// Hydra already recognizes a live login session for the browser (skip) and,
// if so, which subject it belongs to - so LoginHandler can accept the
// challenge immediately instead of unconditionally redirecting to Google
// (Hydra's standard SSO mechanism for e.g. a page reload re-triggering the
// SPA's Authorization Code flow while Hydra's own session cookie is still
// valid).
func (c *HydraClient) GetLoginRequest(ctx context.Context, challenge string) (skip bool, subject string, err error) {
	u := strings.TrimSuffix(c.AdminURL, "/") + "/admin/oauth2/auth/requests/login?" +
		url.Values{"login_challenge": {challenge}}.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false, "", fmt.Errorf("hydralogin: build get login request: %w", err)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return false, "", fmt.Errorf("hydralogin: get login request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return false, "", fmt.Errorf("hydralogin: get login request: unexpected status %d", resp.StatusCode)
	}

	var respBody struct {
		Skip    bool   `json:"skip"`
		Subject string `json:"subject"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&respBody); err != nil {
		return false, "", fmt.Errorf("hydralogin: decode get login request response: %w", err)
	}
	return respBody.Skip, respBody.Subject, nil
}

// AcceptLoginRequest calls Hydra's `PUT /admin/oauth2/auth/requests/login/accept`
// with subject as the resolved User id, and returns the redirect_to URL
// Hydra responds with (design doc 7).
func (c *HydraClient) AcceptLoginRequest(ctx context.Context, challenge, subject string) (string, error) {
	u := strings.TrimSuffix(c.AdminURL, "/") + "/admin/oauth2/auth/requests/login/accept?" +
		url.Values{"login_challenge": {challenge}}.Encode()

	body, err := json.Marshal(map[string]any{
		"subject": subject,
		// Without remember:true, Hydra never sets a login session cookie in
		// the browser, so GetLoginRequest's skip is unconditionally false on
		// every subsequent request - defeating the whole point of
		// LoginHandler's skip branch (silently resuming on page reload
		// instead of bouncing through Google again).
		"remember":     true,
		"remember_for": int64(LoginSessionRememberFor / time.Second),
	})
	if err != nil {
		return "", fmt.Errorf("hydralogin: marshal accept login request body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("hydralogin: build accept login request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("hydralogin: accept login request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("hydralogin: accept login request: unexpected status %d", resp.StatusCode)
	}

	var respBody struct {
		RedirectTo string `json:"redirect_to"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&respBody); err != nil {
		return "", fmt.Errorf("hydralogin: decode accept login request response: %w", err)
	}
	return respBody.RedirectTo, nil
}

// GetConsentRequest calls Hydra's `GET /admin/oauth2/auth/requests/consent`
// to confirm challenge is still a live consent_challenge, and returns what was
// requested and by which client (design doc 7).
func (c *HydraClient) GetConsentRequest(ctx context.Context, challenge string) (ConsentRequest, error) {
	u := strings.TrimSuffix(c.AdminURL, "/") + "/admin/oauth2/auth/requests/consent?" +
		url.Values{"consent_challenge": {challenge}}.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return ConsentRequest{}, fmt.Errorf("hydralogin: build get consent request: %w", err)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return ConsentRequest{}, fmt.Errorf("hydralogin: get consent request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return ConsentRequest{}, fmt.Errorf("hydralogin: get consent request: unexpected status %d", resp.StatusCode)
	}

	var respBody struct {
		RequestedScope    []string `json:"requested_scope"`
		RequestedAudience []string `json:"requested_access_token_audience"`
		Subject           string   `json:"subject"`
		RequestURL        string   `json:"request_url"`
		Client            struct {
			RedirectURIs []string `json:"redirect_uris"`
			ID           string   `json:"client_id"`
			Name         string   `json:"client_name"`
			Audience     []string `json:"audience"`
		} `json:"client"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&respBody); err != nil {
		return ConsentRequest{}, fmt.Errorf("hydralogin: decode get consent request response: %w", err)
	}
	redirectURIs := respBody.Client.RedirectURIs
	if requested := redirectURIOf(respBody.RequestURL); requested != "" {
		redirectURIs = []string{requested}
	}
	deviceFlow := isDeviceFlow(respBody.RequestURL)
	if deviceFlow {
		redirectURIs = nil
	}
	return ConsentRequest{
		Subject:           respBody.Subject,
		RedirectURIs:      redirectURIs,
		RequestedScope:    respBody.RequestedScope,
		RequestedAudience: respBody.RequestedAudience,
		ClientID:          respBody.Client.ID,
		ClientName:        respBody.Client.Name,
		ClientAudience:    respBody.Client.Audience,
		DeviceFlow:        deviceFlow,
	}, nil
}

// redirectURIOf returns the redirect_uri of an authorization request URL, or "".
func redirectURIOf(requestURL string) string {
	u, err := url.Parse(requestURL)
	if err != nil {
		return ""
	}
	return u.Query().Get("redirect_uri")
}

// RejectConsentRequest calls Hydra's
// `PUT /admin/oauth2/auth/requests/consent/reject` and returns the redirect_to
// URL, which takes the refusal back to the client.
func (c *HydraClient) RejectConsentRequest(ctx context.Context, challenge string) (string, error) {
	u := strings.TrimSuffix(c.AdminURL, "/") + "/admin/oauth2/auth/requests/consent/reject?" +
		url.Values{"consent_challenge": {challenge}}.Encode()
	body, err := json.Marshal(map[string]string{"error": "access_denied", "error_description": "The user denied access."})
	if err != nil {
		return "", fmt.Errorf("hydralogin: marshal reject consent request body: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("hydralogin: build reject consent request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("hydralogin: reject consent request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("hydralogin: reject consent request: unexpected status %d", resp.StatusCode)
	}

	var respBody struct {
		RedirectTo string `json:"redirect_to"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&respBody); err != nil {
		return "", fmt.Errorf("hydralogin: decode reject consent request response: %w", err)
	}
	return respBody.RedirectTo, nil
}

// AcceptConsentRequest calls Hydra's
// `PUT /admin/oauth2/auth/requests/consent/accept` granting grantedScope
// and grantedAudience, and returns the redirect_to URL Hydra responds with
// (design doc 7). Hydra only ever includes an entry in the issued token's
// `aud` claim if it was both requested and explicitly granted here -
// granting scope alone is not enough (confirmed against a real Hydra
// container).
func (c *HydraClient) AcceptConsentRequest(ctx context.Context, challenge string, grantedScope, grantedAudience []string) (string, error) {
	u := strings.TrimSuffix(c.AdminURL, "/") + "/admin/oauth2/auth/requests/consent/accept?" +
		url.Values{"consent_challenge": {challenge}}.Encode()

	body, err := json.Marshal(map[string]any{
		"grant_scope":                 grantedScope,
		"grant_access_token_audience": grantedAudience,
	})
	if err != nil {
		return "", fmt.Errorf("hydralogin: marshal accept consent request body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("hydralogin: build accept consent request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("hydralogin: accept consent request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("hydralogin: accept consent request: unexpected status %d", resp.StatusCode)
	}

	var respBody struct {
		RedirectTo string `json:"redirect_to"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&respBody); err != nil {
		return "", fmt.Errorf("hydralogin: decode accept consent request response: %w", err)
	}
	return respBody.RedirectTo, nil
}

// GetLogoutRequest calls Hydra's `GET /admin/oauth2/auth/requests/logout`
// to confirm challenge is still a live logout_challenge. The response body
// is not needed by LogoutHandler, which only needs to know whether the
// challenge is valid before accepting it - so it is discarded once the
// status code has been checked (design doc 5.1).
func (c *HydraClient) GetLogoutRequest(ctx context.Context, challenge string) error {
	u := strings.TrimSuffix(c.AdminURL, "/") + "/admin/oauth2/auth/requests/logout?" +
		url.Values{"logout_challenge": {challenge}}.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("hydralogin: build get logout request: %w", err)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("hydralogin: get logout request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("hydralogin: get logout request: unexpected status %d", resp.StatusCode)
	}
	return nil
}

// AcceptLogoutRequest calls Hydra's
// `PUT /admin/oauth2/auth/requests/logout/accept`, ending the session
// challenge refers to, and returns the redirect_to URL Hydra responds with
// (design doc 5.1).
func (c *HydraClient) AcceptLogoutRequest(ctx context.Context, challenge string) (string, error) {
	u := strings.TrimSuffix(c.AdminURL, "/") + "/admin/oauth2/auth/requests/logout/accept?" +
		url.Values{"logout_challenge": {challenge}}.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, nil)
	if err != nil {
		return "", fmt.Errorf("hydralogin: build accept logout request: %w", err)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("hydralogin: accept logout request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("hydralogin: accept logout request: unexpected status %d", resp.StatusCode)
	}

	var respBody struct {
		RedirectTo string `json:"redirect_to"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&respBody); err != nil {
		return "", fmt.Errorf("hydralogin: decode accept logout request response: %w", err)
	}
	return respBody.RedirectTo, nil
}

// CreateClient calls Hydra's `POST /admin/clients` to provision a
// grant_types=[client_credentials] OAuth2 client for a ServiceAccount named
// name, and returns its client_id/client_secret (design doc 7,
// "ServiceAccount（Client Credentials）とHydraの対応"). clientSecret is only
// ever returned by this call - callers must persist it (or hand it to the
// end user) immediately, since Hydra does not return it again afterwards.
//
// A non-empty requestedClientID is sent as the client's id so the caller can
// derive it from its own record and find (and remove) the client again even if
// it never learns the response; empty lets Hydra generate one.
func (c *HydraClient) CreateClient(ctx context.Context, requestedClientID, name string) (clientID, clientSecret string, err error) {
	u := strings.TrimSuffix(c.AdminURL, "/") + "/admin/clients"

	// audience must be set here (rather than left for the caller to request
	// per-token, as Hydra requires it pre-authorized on the client before
	// any token request naming it can succeed) so that ForwardAuth's
	// Verifier - which rejects any token whose aud doesn't contain
	// GatewayAudience (ADR-0012) - accepts this ServiceAccount's tokens too.
	//
	// The MCP audience and scopes are allowed as well (ADR-0166): a token request
	// still names the audience it wants, and Hydra grants only that, so Gateway
	// tokens are unchanged. A ServiceAccount has no one to consent for it, and
	// what it may do is bounded by its roles, so no scope narrows it further.
	payload := map[string]any{
		"client_name": name,
		"grant_types": []string{"client_credentials"},
		"audience":    []string{GatewayAudience, mcpaccess.Audience},
		"scope":       mcpaccess.ScopeRead + " " + mcpaccess.ScopeWrite,
	}
	if requestedClientID != "" {
		payload["client_id"] = requestedClientID
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", "", fmt.Errorf("hydralogin: marshal create client request body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return "", "", fmt.Errorf("hydralogin: build create client request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", "", fmt.Errorf("hydralogin: create client: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("hydralogin: create client: unexpected status %d", resp.StatusCode)
	}

	var respBody struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&respBody); err != nil {
		return "", "", fmt.Errorf("hydralogin: decode create client response: %w", err)
	}
	return respBody.ClientID, respBody.ClientSecret, nil
}

// RotateSecret generates a fresh high-entropy secret locally and calls
// Hydra's `PATCH /admin/clients/{id}` with a JSON Patch (RFC 6902) that sets
// client_secret to that value. This is not v26.2.0's
// `POST /admin/clients/{id}/secrets/rotate` (that endpoint 404s on v26.2.0 -
// confirmed against a real container; it was added in a later Hydra
// release) and it must NOT set client_secret to "" expecting Hydra to
// generate one: Hydra's PATCH stores whatever value is supplied, literally,
// including an empty string (ory/hydra issue #2869) - so an empty patch
// silently leaves the client with a blank secret rather than a rotated one.
// Generating the plaintext here means the response never needs to be
// trusted to echo it back. The client itself (and its client_id) is left
// untouched (design doc 7, "シークレットローテーション").
func (c *HydraClient) RotateSecret(ctx context.Context, clientID string) (newSecret string, err error) {
	newSecret, err = generateClientSecret()
	if err != nil {
		return "", fmt.Errorf("hydralogin: generate rotated secret: %w", err)
	}

	u := strings.TrimSuffix(c.AdminURL, "/") + "/admin/clients/" + url.PathEscape(clientID)

	body, err := json.Marshal([]map[string]any{
		{"op": "replace", "path": "/client_secret", "value": newSecret},
	})
	if err != nil {
		return "", fmt.Errorf("hydralogin: marshal rotate secret request body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, u, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("hydralogin: build rotate secret request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("hydralogin: rotate secret: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("hydralogin: rotate secret: unexpected status %d", resp.StatusCode)
	}
	return newSecret, nil
}

// generateClientSecret returns a high-entropy, URL-safe opaque secret (32
// random bytes, comparable to the ~26 bytes Hydra itself generates on
// Create) for RotateSecret to hand Hydra explicitly.
func generateClientSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("hydralogin: generate client secret: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// DeleteClient calls Hydra's `DELETE /admin/clients/{id}` to remove
// clientID's OAuth2 client (design doc 7, "ServiceAccount削除時はHydra側の
// クライアントも合わせて削除する").
// ErrClientNotFound means Hydra has no client with the requested id.
var ErrClientNotFound = errors.New("hydralogin: hydra client not found")

func (c *HydraClient) DeleteClient(ctx context.Context, clientID string) error {
	u := strings.TrimSuffix(c.AdminURL, "/") + "/admin/clients/" + url.PathEscape(clientID)

	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u, nil)
	if err != nil {
		return fmt.Errorf("hydralogin: build delete client request: %w", err)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("hydralogin: delete client: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("hydralogin: delete client %q: %w", clientID, ErrClientNotFound)
	}
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("hydralogin: delete client: unexpected status %d", resp.StatusCode)
	}
	return nil
}

// RegisterPublicClient calls Hydra's `PUT /admin/clients/{id}` ("Set OAuth2
// Client") to idempotently upsert clientID as a browser SPA's OAuth2 client
// (web-console-design.md 5章; also used for Operator Console, ADR-0017/
// ADR-0022) - clientName is purely cosmetic (Hydra's admin-facing
// "client_name" field, e.g. "Web Console" or "Operator Console"), never
// used for authorization. A **public** client (token_endpoint_auth_method
// "none", no client_secret - PKCE is what proves possession of the
// authorization code instead), restricted to the Authorization Code +
// refresh_token grants used by the SPA. scope requests "openid" (ID token,
// needed for 5章's client-side display-only identity check), "offline_access"
// (Hydra otherwise omits the refresh_token this design relies on for
// 5.2章's silent renewal), and "offline" (VS Code's built-in MCP OAuth
// client requests this literal non-standard scope name instead of
// offline_access when authenticating the MCP Adapter's minerva-mcp client;
// Hydra rejects any requested scope not in this allow-list with
// invalid_scope, confirmed live against a real container). Because Set OAuth2 Client
// creates-or-replaces by the given id rather than allocating a new one, this
// is safe to call every time iam-admin boots (unlike CatalogService's
// bit_index allocation, there is no ordering hazard from concurrent
// replicas overwriting the same fixed record).
func (c *HydraClient) RegisterPublicClient(ctx context.Context, clientID, clientName string, redirectURIs, postLogoutRedirectURIs []string) error {
	if clientID == "" {
		return fmt.Errorf("hydralogin: register public client: clientID is required")
	}
	if len(redirectURIs) == 0 {
		return fmt.Errorf("hydralogin: register public client: at least one redirect URI is required")
	}

	return c.upsertClient(ctx, "register public client", clientID, map[string]any{
		"client_id":                  clientID,
		"client_name":                clientName,
		"token_endpoint_auth_method": "none",
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"redirect_uris":              redirectURIs,
		"post_logout_redirect_uris":  postLogoutRedirectURIs,
		"scope":                      "openid offline_access offline",
		"audience":                   []string{GatewayAudience},
	})
}

// cliClientName is the name of the CLIs' own client; registrations cannot use it.
const cliClientName = "minerva CLI"

// DeviceCodeGrantType is the RFC 8628 grant type.
const DeviceCodeGrantType = "urn:ietf:params:oauth:grant-type:device_code"

// RegisterCLIClient idempotently upserts clientID as the public client the
// minerva CLIs and SDKs sign Users in with, over Hydra's device authorization
// grant (ADR-0166). It has no redirect URI: it cannot use the authorization code
// flow.
func (c *HydraClient) RegisterCLIClient(ctx context.Context, clientID string) error {
	if clientID == "" {
		return fmt.Errorf("hydralogin: register cli client: clientID is required")
	}

	return c.upsertClient(ctx, "register cli client", clientID, map[string]any{
		"client_id":                  clientID,
		"client_name":                cliClientName,
		"token_endpoint_auth_method": "none",
		"grant_types":                []string{DeviceCodeGrantType, "refresh_token"},
		"scope":                      "openid offline_access",
		"audience":                   []string{GatewayAudience},
	})
}

// AcceptDeviceUserCode tells Hydra the browser behind challenge typed userCode,
// and returns where it goes next to sign in. It grants nothing: consent follows.
func (c *HydraClient) AcceptDeviceUserCode(ctx context.Context, challenge, userCode string) (string, error) {
	u := strings.TrimSuffix(c.AdminURL, "/") + "/admin/oauth2/auth/requests/device/accept?" +
		url.Values{"device_challenge": {challenge}}.Encode()
	body, err := json.Marshal(map[string]string{"user_code": userCode})
	if err != nil {
		return "", fmt.Errorf("hydralogin: marshal accept user code body: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("hydralogin: build accept user code request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("hydralogin: accept user code: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 && resp.StatusCode < 500 {
		return "", fmt.Errorf("%w (status %d)", ErrDeviceCodeRejected, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("hydralogin: accept user code: unexpected status %d", resp.StatusCode)
	}
	var respBody struct {
		RedirectTo string `json:"redirect_to"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&respBody); err != nil {
		return "", fmt.Errorf("hydralogin: decode accept user code response: %w", err)
	}
	return respBody.RedirectTo, nil
}

// isDeviceFlow reports whether the consent's request_url is Hydra's device
// verification endpoint.
func isDeviceFlow(requestURL string) bool {
	u, err := url.Parse(requestURL)
	return err == nil && strings.HasSuffix(u.Path, "/oauth2/device/verify")
}

// upsertClient idempotently creates-or-updates clientID with body
// (RegisterPublicClient/RegisterCLIClient). Hydra's
// `PUT /admin/clients/{id}` ("Set OAuth2 Client") only *updates* an
// existing client - it 404s for an id that was never created, confirmed
// against a real Hydra v2.2.0 container despite its OpenAPI description
// reading like a create-or-replace upsert. So this always checks existence
// first (clientExists) and only PUTs when the client is already there,
// falling back to `POST /admin/clients` (plain create) otherwise.
func (c *HydraClient) upsertClient(ctx context.Context, op, clientID string, body map[string]any) error {
	exists, err := c.clientExists(ctx, clientID)
	if err != nil {
		return fmt.Errorf("hydralogin: %s: %w", op, err)
	}

	data, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("hydralogin: %s: marshal request body: %w", op, err)
	}

	method, u := http.MethodPost, strings.TrimSuffix(c.AdminURL, "/")+"/admin/clients"
	if exists {
		method, u = http.MethodPut, strings.TrimSuffix(c.AdminURL, "/")+"/admin/clients/"+url.PathEscape(clientID)
	}

	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("hydralogin: %s: build request: %w", op, err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("hydralogin: %s: %w", op, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("hydralogin: %s: unexpected status %d", op, resp.StatusCode)
	}
	return nil
}

// clientExists reports whether clientID is already registered on Hydra, by
// calling `GET /admin/clients/{id}`.
func (c *HydraClient) clientExists(ctx context.Context, clientID string) (bool, error) {
	u := strings.TrimSuffix(c.AdminURL, "/") + "/admin/clients/" + url.PathEscape(clientID)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false, fmt.Errorf("build client existence check request: %w", err)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return false, fmt.Errorf("check client existence: %w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	default:
		return false, fmt.Errorf("check client existence: unexpected status %d", resp.StatusCode)
	}
}

// RevokeUserSessions ends everything Hydra holds for subject: the consent
// sessions with the access and refresh tokens issued under them
// (`DELETE /admin/oauth2/auth/sessions/consent?subject=..&all=true`), then the
// browser login session (`DELETE /admin/oauth2/auth/sessions/login?subject=..`).
// Deactivating a user calls it so a 24 hour refresh token cannot bring them back
// (ADR-0139). Both calls are idempotent, so an error is safe to retry; the first
// failure is returned without attempting the second.
func (c *HydraClient) RevokeUserSessions(ctx context.Context, subject string) error {
	base := strings.TrimSuffix(c.AdminURL, "/") + "/admin/oauth2/auth/sessions/"
	targets := []string{
		base + "consent?" + url.Values{"subject": {subject}, "all": {"true"}}.Encode(),
		base + "login?" + url.Values{"subject": {subject}}.Encode(),
	}
	for _, u := range targets {
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u, nil)
		if err != nil {
			return fmt.Errorf("hydralogin: build revoke sessions request: %w", err)
		}
		resp, err := c.httpClient().Do(req)
		if err != nil {
			return fmt.Errorf("hydralogin: revoke sessions: %w", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
			return fmt.Errorf("hydralogin: revoke sessions: unexpected status %d", resp.StatusCode)
		}
	}
	return nil
}

// RevokeClientSessions revokes what subject granted clientID, which invalidates
// its refresh tokens.
func (c *HydraClient) RevokeClientSessions(ctx context.Context, subject, clientID string) error {
	u := strings.TrimSuffix(c.AdminURL, "/") + "/admin/oauth2/auth/sessions/consent?" +
		url.Values{"subject": {subject}, "client": {clientID}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u, nil)
	if err != nil {
		return fmt.Errorf("hydralogin: build revoke client sessions request: %w", err)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("hydralogin: revoke client sessions: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("hydralogin: revoke client sessions: unexpected status %d", resp.StatusCode)
	}
	return nil
}

// CreateMCPClient creates a client for one dynamic registration (ADR-0165) and
// uses spec.ID as its client_id. It is always a public client for the MCP
// audience and scopes, whatever the registration asked for: a client that
// registers itself must never reach the gateway audience, and a user still has
// to consent before it gets a token.
func (c *HydraClient) CreateMCPClient(ctx context.Context, spec MCPClientSpec) error {
	body, err := json.Marshal(map[string]any{
		"client_id":                  spec.ID,
		"client_name":                spec.Name,
		"token_endpoint_auth_method": "none",
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"redirect_uris":              spec.RedirectURIs,
		"scope":                      strings.Join(mcpClientScopes, " "),
		"audience":                   []string{mcpaccess.Audience},
		"metadata":                   map[string]any{"registered_dynamically": true},
	})
	if err != nil {
		return fmt.Errorf("hydralogin: create mcp client: marshal request body: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(c.AdminURL, "/")+"/admin/clients", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("hydralogin: create mcp client: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("hydralogin: create mcp client: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("hydralogin: create mcp client: unexpected status %d", resp.StatusCode)
	}
	return nil
}
