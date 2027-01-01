package auth

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/sync/singleflight"
)

// Environment variables consulted by Resolver at priority #2 (design doc
// 4.1 章): ServiceAccount credentials for non-interactive (CI/CD) use.
const (
	EnvServiceAccountClientID     = "MINERVA_SERVICE_ACCOUNT_CLIENT_ID"
	EnvServiceAccountClientSecret = "MINERVA_SERVICE_ACCOUNT_CLIENT_SECRET"
)

// Resolver produces a valid bearer access token for gRPC calls, resolving
// credentials in the priority order design doc 4.1 章 specifies:
//
//  1. ServiceAccount, if set explicitly (e.g. the SDK's WithServiceAccountKey)
//  2. MINERVA_SERVICE_ACCOUNT_CLIENT_ID / _CLIENT_SECRET env vars
//  3. Workload Identity, when GatewayURL is set and a projected token exists
//  4. a ServiceAccount saved in Store for Profile
//  5. a User's saved refresh_token for Profile, loaded from Store
//
// Refreshing a User's access token is single-flighted per profile (design
// doc 4.3 章): concurrent gRPC calls sharing an expired token trigger at
// most one refresh request, and every caller waiting on it observes the
// same refreshed token. Other processes are kept out by the Store's lock:
// Hydra revokes the whole login when a refresh token is presented twice.
type Resolver struct {
	// Profile selects which Store entry backs priority #3. Required only
	// for the User fallback.
	Profile string
	// Store persists/looks up the User's refresh token. Required only for
	// the User fallback.
	Store *Store
	// ServiceAccount, if non-nil, is used directly (priority #1) without
	// consulting env vars or Store.
	ServiceAccount *ServiceAccountConfig
	// DeviceFlowClientID/DeviceFlowTokenURL identify the CLI's public OAuth2
	// client (ADR-0018) used to refresh a User's access token from its
	// stored refresh_token (priority #3), and back priority #2's
	// ServiceAccount token URL when TokenURL isn't otherwise specified.
	DeviceFlowClientID string
	DeviceFlowTokenURL string
	// GatewayURL is the gateway origin for the Workload Identity exchange
	// (priority #3). Workload Identity is only considered when it is set.
	GatewayURL string
	// WorkloadIdentityTokenPath is the projected token file; empty uses
	// DefaultWorkloadIdentityTokenPath.
	WorkloadIdentityTokenPath string

	mu      sync.Mutex
	sf      singleflight.Group
	saToken *oauth2.Token
	wi      *WorkloadIdentity
}

// tokenRequestTimeout bounds a token request shared between callers, which no
// single caller's context can cancel.
const tokenRequestTimeout = 30 * time.Second

// shared runs fetch once for all concurrent callers of key. The request keeps
// ctx's values but not its cancellation: a caller that gives up must not fail
// the others, and each one returns as soon as its own context is done. fetch
// bounds its own token request with tokenRequestTimeout.
func (r *Resolver) shared(ctx context.Context, key string, fetch func(context.Context) (string, error)) (string, error) {
	done := r.sf.DoChan(key, func() (any, error) {
		return fetch(context.WithoutCancel(ctx))
	})
	select {
	case <-ctx.Done():
		return "", fmt.Errorf("auth: wait for access token: %w", ctx.Err())
	case res := <-done:
		if res.Err != nil {
			return "", res.Err
		}
		return res.Val.(string), nil
	}
}

// Token returns a valid bearer access token, resolving credentials per the
// priority order documented on Resolver.
func (r *Resolver) Token(ctx context.Context) (string, error) {
	if sa, ok := r.explicitOrEnvServiceAccount(); ok {
		return r.serviceAccountToken(ctx, sa)
	}
	if wi := r.workloadIdentity(); wi != nil {
		return wi.Token(ctx)
	}
	if sa, ok := r.savedServiceAccount(); ok {
		return r.serviceAccountToken(ctx, sa)
	}
	return r.userToken(ctx)
}

// workloadIdentity returns the Workload Identity client when the projected
// token file exists, nil otherwise. The client is kept so its token cache
// survives across calls.
func (r *Resolver) workloadIdentity() *WorkloadIdentity {
	if r.GatewayURL == "" {
		return nil
	}
	path := r.WorkloadIdentityTokenPath
	if path == "" {
		path = DefaultWorkloadIdentityTokenPath
	}
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.wi == nil {
		r.wi = NewWorkloadIdentity(r.GatewayURL, path)
	}
	return r.wi
}

func (r *Resolver) explicitOrEnvServiceAccount() (ServiceAccountConfig, bool) {
	if r.ServiceAccount != nil {
		return *r.ServiceAccount, true
	}
	if clientID, clientSecret := os.Getenv(EnvServiceAccountClientID), os.Getenv(EnvServiceAccountClientSecret); clientID != "" && clientSecret != "" {
		return ServiceAccountConfig{ClientID: clientID, ClientSecret: clientSecret, TokenURL: r.DeviceFlowTokenURL}, true
	}
	return ServiceAccountConfig{}, false
}

func (r *Resolver) savedServiceAccount() (ServiceAccountConfig, bool) {
	// Priority #3's other shape: a ServiceAccount logged in via `minerva
	// auth login --service-account-key=<file>` and persisted to Store
	// (design doc 4 章's "auth login" row for Client Credentials).
	if r.Store != nil && r.Profile != "" {
		if creds, err := r.Store.Load(r.Profile); err == nil && creds.ServiceAccountClientID != "" {
			return ServiceAccountConfig{ClientID: creds.ServiceAccountClientID, ClientSecret: creds.ServiceAccountClientSecret, TokenURL: r.DeviceFlowTokenURL}, true
		}
	}
	return ServiceAccountConfig{}, false
}

// serviceAccountToken caches the token itself rather than an
// oauth2.TokenSource, which would keep the first caller's context for every
// later renewal.
func (r *Resolver) serviceAccountToken(ctx context.Context, sa ServiceAccountConfig) (string, error) {
	if tok := r.cachedServiceAccountToken(); tok != "" {
		return tok, nil
	}
	return r.shared(ctx, "service-account", func(requestCtx context.Context) (string, error) {
		if tok := r.cachedServiceAccountToken(); tok != "" {
			return tok, nil
		}
		requestCtx, cancel := context.WithTimeout(requestCtx, tokenRequestTimeout)
		defer cancel()
		tok, err := GetServiceAccountToken(requestCtx, sa)
		if err != nil {
			return "", fmt.Errorf("auth: get service account token: %w", err)
		}
		r.mu.Lock()
		r.saToken = tok
		r.mu.Unlock()
		return tok.AccessToken, nil
	})
}

func (r *Resolver) cachedServiceAccountToken() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.saToken.Valid() {
		return ""
	}
	return r.saToken.AccessToken
}

// expiryDelta is how long before its expiry a cached User access token is
// renewed (the margin golang.org/x/oauth2 uses). Without it a token could
// expire on its way to the server and be rejected with 401.
const expiryDelta = 10 * time.Second

func usable(c Credentials) bool {
	return c.AccessToken != "" && time.Now().Before(c.Expiry.Add(-expiryDelta))
}

func (r *Resolver) userToken(ctx context.Context) (string, error) {
	if r.Store == nil || r.Profile == "" {
		return "", fmt.Errorf("auth: no credentials configured; run `minerva auth login` or set %s/%s", EnvServiceAccountClientID, EnvServiceAccountClientSecret)
	}

	creds, err := r.Store.Load(r.Profile)
	if err != nil {
		return "", fmt.Errorf("auth: no saved credentials for profile %q; run `minerva auth login`: %w", r.Profile, err)
	}
	if usable(creds) {
		return creds.AccessToken, nil
	}

	return r.shared(ctx, "user/"+r.Profile, func(requestCtx context.Context) (string, error) {
		var token string
		err := r.Store.locked(requestCtx, func() error {
			var err error
			token, err = r.refreshUserToken(requestCtx, creds)
			return err
		})
		return token, err
	})
}

// refreshUserToken runs inside the singleflight group and with the Store
// locked: only one goroutine of one process executes this at a time. It
// re-checks the Store first, so a caller that arrives after a concurrent
// refresh already completed reuses that result instead of refreshing twice
// in a row.
func (r *Resolver) refreshUserToken(ctx context.Context, staleCreds Credentials) (string, error) {
	if fresh, err := r.Store.Load(r.Profile); err == nil && usable(fresh) {
		return fresh.AccessToken, nil
	} else if err == nil {
		staleCreds = fresh
	}

	cfg := &oauth2.Config{
		ClientID: r.DeviceFlowClientID,
		Endpoint: oauth2.Endpoint{TokenURL: r.DeviceFlowTokenURL},
	}
	ctx, cancel := context.WithTimeout(ctx, tokenRequestTimeout)
	defer cancel()
	tok, err := cfg.TokenSource(ctx, &oauth2.Token{RefreshToken: staleCreds.RefreshToken}).Token()
	if err != nil {
		return "", fmt.Errorf("auth: refresh user access token: %w", err)
	}

	// Hydra does not always rotate the refresh_token on refresh; keep the
	// existing one when the response omits it (design doc 4.3 章).
	refreshToken := tok.RefreshToken
	if refreshToken == "" {
		refreshToken = staleCreds.RefreshToken
	}
	if err := r.Store.save(r.Profile, Credentials{
		RefreshToken: refreshToken,
		AccessToken:  tok.AccessToken,
		Expiry:       tok.Expiry,
	}); err != nil {
		return "", fmt.Errorf("auth: persist refreshed credentials: %w", err)
	}
	return tok.AccessToken, nil
}
