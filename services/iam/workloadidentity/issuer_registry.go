package workloadidentity

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	// issuerRefreshMinInterval limits how often an unknown issuer may trigger
	// a re-read of the cluster list, so forged tokens naming random issuers
	// cannot turn IAM into a load generator against the Project Service.
	issuerRefreshMinInterval = 10 * time.Second
	// clusterJWKSTimeout bounds one fetch of a cluster's public JWKS.
	clusterJWKSTimeout = 10 * time.Second
)

// ClusterIssuer is one workload cluster's OIDC issuer and the public URL of
// its JWKS (ADR-0097). Both come from the Project Service's cluster list.
type ClusterIssuer struct {
	ClusterID string
	Issuer    string
	JWKSURL   string
}

// IssuerLister reads the registered workload clusters' issuers.
type IssuerLister interface {
	ListClusterIssuers(ctx context.Context) ([]ClusterIssuer, error)
}

// IssuerSource is a registered issuer with the reader of its signing keys.
type IssuerSource struct {
	Issuer string
	JWKS   *K8sJWKS
}

// IssuerRegistry maps a token's issuer to that cluster's JWKS (ADR-0097).
// Each cluster publishes its JWKS through its public OIDC discovery, so the
// fetches are unauthenticated and need no per-cluster credentials.
type IssuerRegistry struct {
	lister        IssuerLister
	client        *http.Client
	now           func() time.Time
	allowInsecure bool

	// refreshMu serialises the reads of the cluster list. mu guards the
	// cache below and is never held across a read, so a lookup the cache can
	// answer does not wait for one.
	refreshMu   sync.Mutex
	mu          sync.Mutex
	ordered     []IssuerSource
	byIssuer    map[string]*K8sJWKS
	issuerOf    map[string]string // cluster ID -> issuer
	urlOf       map[string]string
	refreshedAt time.Time
	refreshed   bool
}

// IssuerRegistryOption configures NewIssuerRegistry.
type IssuerRegistryOption func(*IssuerRegistry)

// AllowInsecureJWKS lets the registry fetch a JWKS over plain HTTP. It exists
// for the development stack, whose clusters publish their keys through an
// in-cluster proxy; leave it off everywhere else.
func AllowInsecureJWKS() IssuerRegistryOption {
	return func(r *IssuerRegistry) { r.allowInsecure = true }
}

// NewIssuerRegistry builds a registry. A nil client means a plain client with
// a short timeout.
//
// Whoever can write the cluster list can choose the keys IAM trusts for an
// issuer, so a cluster whose JWKS URL is not https is ignored (it stays an
// unknown issuer) unless AllowInsecureJWKS is given: a plain-HTTP fetch would
// let anyone on the path substitute the keys.
func NewIssuerRegistry(lister IssuerLister, client *http.Client, opts ...IssuerRegistryOption) *IssuerRegistry {
	if client == nil {
		client = &http.Client{Timeout: clusterJWKSTimeout}
	}
	r := &IssuerRegistry{lister: lister, client: client, now: time.Now, byIssuer: map[string]*K8sJWKS{}, issuerOf: map[string]string{}, urlOf: map[string]string{}}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// acceptsJWKSURL reports whether raw may be fetched: https always, http only
// when AllowInsecureJWKS was given.
func (r *IssuerRegistry) acceptsJWKSURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	return u.Scheme == "https" || (r.allowInsecure && u.Scheme == "http")
}

// JWKSFor returns the key source of a registered issuer. An issuer not in the
// cached list triggers one re-read of the cluster list, at most once per
// issuerRefreshMinInterval. A failed re-read keeps the previous list.
func (r *IssuerRegistry) JWKSFor(ctx context.Context, issuer string) (*K8sJWKS, error) {
	var jwks *K8sJWKS
	found := func() bool {
		var ok bool
		jwks, ok = r.byIssuer[issuer]
		return ok
	}
	if err := r.lookup(ctx, found); err != nil {
		return nil, err
	}
	if jwks == nil {
		return nil, fmt.Errorf("unknown issuer %q", issuer)
	}
	return jwks, nil
}

// IssuerForCluster returns the issuer of a registered cluster, or an error
// wrapping ErrUnknownCluster. A cluster not in the cached list triggers one
// re-read, throttled like JWKSFor.
func (r *IssuerRegistry) IssuerForCluster(ctx context.Context, clusterID string) (string, error) {
	var issuer string
	found := func() bool {
		var ok bool
		issuer, ok = r.issuerOf[clusterID]
		return ok
	}
	if err := r.lookup(ctx, found); err != nil {
		return "", err
	}
	if issuer == "" {
		return "", fmt.Errorf("%w: %s", ErrUnknownCluster, clusterID)
	}
	return issuer, nil
}

// ClusterForIssuer returns the cluster id registered for issuer, or an error
// wrapping ErrUnknownCluster. An issuer not in the cached list triggers one
// throttled re-read, like JWKSFor.
func (r *IssuerRegistry) ClusterForIssuer(ctx context.Context, issuer string) (string, error) {
	var cluster string
	found := func() bool {
		for id, iss := range r.issuerOf {
			if iss == issuer {
				cluster = id
				return true
			}
		}
		return false
	}
	if err := r.lookup(ctx, found); err != nil {
		return "", err
	}
	if cluster == "" {
		return "", fmt.Errorf("%w: issuer %q", ErrUnknownCluster, issuer)
	}
	return cluster, nil
}

// IssuerJWKs returns the current signing keys of a registered issuer, so the
// registry is the IssuerKeySource Hydra trust registration reads.
func (r *IssuerRegistry) IssuerJWKs(ctx context.Context, issuer string) ([]json.RawMessage, error) {
	jwks, err := r.JWKSFor(ctx, issuer)
	if err != nil {
		return nil, err
	}
	return jwks.IssuerJWKs(ctx)
}

// lookup runs found against the cache and, when it reports false and the
// throttle window allows it, re-reads the cluster list and runs it again. It
// returns that read's error if the entry is still missing. found is called
// with r.mu held.
func (r *IssuerRegistry) lookup(ctx context.Context, found func() bool) error {
	if r.locked(found) {
		return nil
	}
	r.refreshMu.Lock()
	defer r.refreshMu.Unlock()
	// Whoever held refreshMu may have read the list while this call waited.
	if r.locked(func() bool {
		return found() || (r.refreshed && r.now().Sub(r.refreshedAt) < issuerRefreshMinInterval)
	}) {
		return nil
	}
	if err := r.refresh(ctx); err != nil && !r.locked(found) {
		return err
	}
	r.locked(found)
	return nil
}

func (r *IssuerRegistry) locked(f func() bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return f()
}

// Sources re-reads the cluster list and returns every registered issuer in
// registration order. Unlike JWKSFor it is not throttled: its callers are
// periodic jobs, and a failure is returned so they change nothing.
func (r *IssuerRegistry) Sources(ctx context.Context) ([]IssuerSource, error) {
	r.refreshMu.Lock()
	defer r.refreshMu.Unlock()
	if err := r.refresh(ctx); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]IssuerSource(nil), r.ordered...), nil
}

// refresh replaces the cached list. Callers hold r.refreshMu, not r.mu.
func (r *IssuerRegistry) refresh(ctx context.Context) error {
	r.mu.Lock()
	r.refreshedAt, r.refreshed = r.now(), true
	r.mu.Unlock()
	issuers, err := r.lister.ListClusterIssuers(ctx)
	if err != nil {
		return fmt.Errorf("workloadidentity: list cluster issuers: %w", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	ordered := make([]IssuerSource, 0, len(issuers))
	byIssuer := make(map[string]*K8sJWKS, len(issuers))
	for _, ci := range issuers {
		if ci.Issuer == "" || ci.JWKSURL == "" {
			continue
		}
		if !r.acceptsJWKSURL(ci.JWKSURL) {
			slog.WarnContext(ctx, "workloadidentity: ignoring a cluster whose JWKS URL is not https", "cluster_id", ci.ClusterID, "issuer", ci.Issuer)
			continue
		}
		jwks, ok := r.byIssuer[ci.Issuer]
		if !ok || r.urlOf[ci.Issuer] != ci.JWKSURL {
			jwks = NewK8sJWKS(r.client, ci.JWKSURL)
		}
		byIssuer[ci.Issuer] = jwks
		ordered = append(ordered, IssuerSource{Issuer: ci.Issuer, JWKS: jwks})
	}
	urlOf := make(map[string]string, len(issuers))
	issuerOf := make(map[string]string, len(issuers))
	for _, s := range ordered {
		urlOf[s.Issuer] = s.JWKS.url
	}
	for _, ci := range issuers {
		if ci.ClusterID != "" && byIssuer[ci.Issuer] != nil {
			issuerOf[ci.ClusterID] = ci.Issuer
		}
	}
	r.ordered, r.byIssuer, r.urlOf, r.issuerOf = ordered, byIssuer, urlOf, issuerOf
	return nil
}

// MultiIssuerVerifier verifies projected ServiceAccount tokens from any
// registered workload cluster (ADR-0097). The token's `iss` is read before
// verification only to choose which cluster's keys to verify with; the
// signature is then checked against that cluster's JWKS and `iss` must equal
// the registered issuer, so a forged `iss` cannot select a key it did not
// sign with.
type MultiIssuerVerifier struct {
	registry *IssuerRegistry
	audience string
	algs     []string
}

func NewMultiIssuerVerifier(registry *IssuerRegistry, audience string) *MultiIssuerVerifier {
	return &MultiIssuerVerifier{registry: registry, audience: audience, algs: defaultAllowedAlgorithms}
}

// Verify has the same contract as TokenVerifier.Verify.
func (v *MultiIssuerVerifier) Verify(tokenString string) (VerifiedToken, error) {
	var unverified jwt.RegisteredClaims
	if _, _, err := jwt.NewParser().ParseUnverified(tokenString, &unverified); err != nil {
		return VerifiedToken{}, fmt.Errorf("%w: %v", ErrInvalidToken, err)
	}
	if unverified.Issuer == "" {
		return VerifiedToken{}, fmt.Errorf("%w: missing iss", ErrInvalidToken)
	}
	jwks, err := v.registry.JWKSFor(context.Background(), unverified.Issuer)
	if err != nil {
		return VerifiedToken{}, fmt.Errorf("%w: %v", ErrInvalidToken, err)
	}
	return NewTokenVerifier(TokenVerifierConfig{
		Keyfunc: jwks.Keyfunc, Issuer: unverified.Issuer, Audience: v.audience, AllowedAlgorithms: v.algs,
	}).Verify(tokenString)
}
