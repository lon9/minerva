package hydralogin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/lon9/minerva/pkg/safehttp"
)

// oidcSigningMethods are the ID token signature algorithms accepted. "none"
// and HMAC (which would let anyone holding the public client_id forge tokens
// keyed by a shared secret) are deliberately absent.
var oidcSigningMethods = []string{"RS256", "RS384", "RS512", "ES256", "ES384", "ES512", "PS256", "PS384", "PS512"}

// OIDCConfig configures a generic OpenID Connect login provider (ADR-0120
// Decision 1): endpoints and the JWKS are resolved from Issuer by discovery.
type OIDCConfig struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURL  string
	// Scopes defaults to "openid email" when empty. "openid" is always sent.
	Scopes []string
	// HTTPClient is used for discovery, JWKS and the token endpoint. Build it
	// with safehttp.New. Defaults to the strict client.
	HTTPClient *http.Client
	// AllowInsecure permits http issuers (development and tests only).
	AllowInsecure bool
}

type oidcDiscovery struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	JWKSURI               string   `json:"jwks_uri"`
	TokenAuthMethods      []string `json:"token_endpoint_auth_methods_supported"`
}

// OIDCProvider implements Provider for any OIDC issuer using the
// Authorization Code flow with PKCE and a nonce.
type OIDCProvider struct {
	cfg    OIDCConfig
	client *http.Client

	mu        sync.Mutex
	disc      *oidcDiscovery
	keyfn     jwt.Keyfunc
	closeKeys context.CancelFunc
}

// NewOIDCProvider validates cfg. Discovery runs lazily on first use so a
// temporarily unreachable IdP does not stop IAM Admin from starting.
func NewOIDCProvider(cfg OIDCConfig) (*OIDCProvider, error) {
	if _, err := safehttp.CheckURL(cfg.Issuer, cfg.AllowInsecure); err != nil {
		return nil, fmt.Errorf("oidc issuer: %w", err)
	}
	if cfg.ClientID == "" || cfg.ClientSecret == "" || cfg.RedirectURL == "" {
		return nil, errors.New("hydralogin: oidc provider needs client_id, client_secret and redirect_url")
	}
	client := cfg.HTTPClient
	if client == nil {
		client = safehttp.New(safehttp.Options{AllowInsecure: cfg.AllowInsecure})
	}
	return &OIDCProvider{cfg: cfg, client: client}, nil
}

// Close stops the background JWKS refresh.
func (p *OIDCProvider) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closeKeys != nil {
		p.closeKeys()
	}
}

func (p *OIDCProvider) discover(ctx context.Context) (*oidcDiscovery, jwt.Keyfunc, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.disc != nil {
		return p.disc, p.keyfn, nil
	}
	issuer := strings.TrimRight(p.cfg.Issuer, "/")
	var d oidcDiscovery
	if err := p.getJSON(ctx, issuer+"/.well-known/openid-configuration", &d); err != nil {
		return nil, nil, fmt.Errorf("hydralogin: oidc discovery for %s: %w", p.cfg.Issuer, err)
	}
	if strings.TrimRight(d.Issuer, "/") != issuer {
		return nil, nil, fmt.Errorf("hydralogin: oidc discovery issuer mismatch (got %q)", d.Issuer)
	}
	for _, u := range []string{d.AuthorizationEndpoint, d.TokenEndpoint, d.JWKSURI} {
		if _, err := safehttp.CheckURL(u, p.cfg.AllowInsecure); err != nil {
			return nil, nil, fmt.Errorf("hydralogin: oidc discovery endpoint: %w", err)
		}
	}
	// The JWKS refresh outlives this request, so it gets its own context.
	keyCtx, cancel := context.WithCancel(context.Background())
	kf, err := keyfunc.NewDefaultOverrideCtx(keyCtx, []string{d.JWKSURI}, keyfunc.Override{Client: p.client})
	if err != nil {
		cancel()
		return nil, nil, fmt.Errorf("hydralogin: fetch oidc jwks: %w", err)
	}
	p.disc, p.keyfn, p.closeKeys = &d, kf.Keyfunc, cancel
	return p.disc, p.keyfn, nil
}

func (p *OIDCProvider) getJSON(ctx context.Context, rawURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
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

func (p *OIDCProvider) scopes() string {
	seen := map[string]bool{"openid": true}
	out := []string{"openid"}
	scopes := p.cfg.Scopes
	if len(scopes) == 0 {
		scopes = []string{"email"}
	}
	for _, s := range scopes {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return strings.Join(out, " ")
}

// AuthCodeURL implements Provider. It fails when discovery does, which the
// login handler reports as the provider being unavailable.
func (p *OIDCProvider) AuthCodeURL(ctx context.Context, req AuthRequest) (string, error) {
	d, _, err := p.discover(ctx)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(d.AuthorizationEndpoint)
	if err != nil {
		return "", fmt.Errorf("hydralogin: oidc authorization endpoint: %w", err)
	}
	q := u.Query()
	q.Set("client_id", p.cfg.ClientID)
	q.Set("redirect_uri", p.cfg.RedirectURL)
	q.Set("response_type", "code")
	q.Set("scope", p.scopes())
	q.Set("state", req.State)
	q.Set("nonce", req.Nonce)
	q.Set("code_challenge", req.CodeChallenge)
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

type oidcIDClaims struct {
	jwt.RegisteredClaims
	Email         string `json:"email"`
	EmailVerified any    `json:"email_verified"`
	Nonce         string `json:"nonce"`
}

// emailVerified accepts both the spec's boolean and the "true" string some
// IdPs send. Anything else counts as unverified.
func (c oidcIDClaims) emailVerified() bool {
	switch v := c.EmailVerified.(type) {
	case bool:
		return v
	case string:
		return v == "true"
	}
	return false
}

// Exchange implements Provider: it redeems the code with the PKCE verifier,
// then verifies the ID token's signature, iss, aud, exp and nonce.
func (p *OIDCProvider) Exchange(ctx context.Context, code string, v ExchangeParams) (Identity, error) {
	d, keyfn, err := p.discover(ctx)
	if err != nil {
		return Identity{}, err
	}
	idToken, err := p.redeemCode(ctx, d, code, v.CodeVerifier)
	if err != nil {
		return Identity{}, err
	}
	claims := &oidcIDClaims{}
	if _, err := jwt.ParseWithClaims(idToken, claims, keyfn,
		jwt.WithValidMethods(oidcSigningMethods),
		jwt.WithIssuer(d.Issuer),
		jwt.WithAudience(p.cfg.ClientID),
		jwt.WithExpirationRequired(),
	); err != nil {
		return Identity{}, fmt.Errorf("hydralogin: verify oidc id token: %w", err)
	}
	if claims.Subject == "" {
		return Identity{}, errors.New("hydralogin: oidc id token missing sub claim")
	}
	if v.Nonce == "" || claims.Nonce != v.Nonce {
		return Identity{}, errors.New("hydralogin: oidc id token nonce mismatch")
	}
	return Identity{Subject: claims.Subject, Email: claims.Email, EmailVerified: claims.Email != "" && claims.emailVerified()}, nil
}

func (p *OIDCProvider) redeemCode(ctx context.Context, d *oidcDiscovery, code, verifier string) (string, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", p.cfg.RedirectURL)
	form.Set("code_verifier", verifier)

	useBasic := len(d.TokenAuthMethods) > 0 && !contains(d.TokenAuthMethods, "client_secret_post") && contains(d.TokenAuthMethods, "client_secret_basic")
	if !useBasic {
		form.Set("client_id", p.cfg.ClientID)
		form.Set("client_secret", p.cfg.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("hydralogin: build oidc token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if useBasic {
		req.SetBasicAuth(url.QueryEscape(p.cfg.ClientID), url.QueryEscape(p.cfg.ClientSecret))
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("hydralogin: exchange oidc auth code: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("hydralogin: exchange oidc auth code: unexpected status %d", resp.StatusCode)
	}
	var body struct {
		IDToken string `json:"id_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, safehttp.MaxResponseBytes)).Decode(&body); err != nil {
		return "", fmt.Errorf("hydralogin: decode oidc token response: %w", err)
	}
	if body.IDToken == "" {
		return "", errors.New("hydralogin: oidc token response missing id_token")
	}
	return body.IDToken, nil
}

func contains(list []string, s string) bool {
	return slices.Contains(list, s)
}
