package workloadidentity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/golang-jwt/jwt/v5"
)

const (
	// jwksMinRefetch limits how often an unknown kid may trigger a refetch,
	// so a flood of forged tokens cannot turn IAM into a load generator
	// against the Kubernetes API server.
	jwksMinRefetch = 10 * time.Second
	jwksMaxBody    = 1 << 20
)

// K8sJWKS reads the Kubernetes service account issuer's JWKS. It backs both
// projected-token verification (Keyfunc) and Hydra trust registration
// (IssuerJWKs). The http.Client carries whatever in-cluster credentials and CA
// the API server's discovery endpoint requires.
type K8sJWKS struct {
	client *http.Client
	url    string
	now    func() time.Time

	mu        sync.Mutex
	raw       json.RawMessage
	kf        keyfunc.Keyfunc
	fetchedAt time.Time
	// failedAt/failedErr remember the last failed fetch so an outage costs one
	// request per jwksMinRefetch, not one (serialized) request per caller.
	failedAt  time.Time
	failedErr error
}

func NewK8sJWKS(client *http.Client, jwksURL string) *K8sJWKS {
	return &K8sJWKS{client: client, url: jwksURL, now: time.Now}
}

func (j *K8sJWKS) fetch(ctx context.Context) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, j.url, nil)
	if err != nil {
		return nil, fmt.Errorf("workloadidentity: build jwks request: %w", err)
	}
	resp, err := j.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("workloadidentity: fetch jwks: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("workloadidentity: fetch jwks: unexpected status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, jwksMaxBody))
	if err != nil {
		return nil, fmt.Errorf("workloadidentity: read jwks: %w", err)
	}
	return raw, nil
}

// refresh replaces the cached key set. Callers hold j.mu.
func (j *K8sJWKS) refresh(ctx context.Context) error {
	if j.failedErr != nil && j.now().Sub(j.failedAt) < jwksMinRefetch {
		return j.failedErr
	}
	err := j.load(ctx)
	if err != nil {
		j.failedAt, j.failedErr = j.now(), err
		return err
	}
	j.failedErr = nil
	return nil
}

func (j *K8sJWKS) load(ctx context.Context) error {
	raw, err := j.fetch(ctx)
	if err != nil {
		return err
	}
	kf, err := keyfunc.NewJWKSetJSON(raw)
	if err != nil {
		return fmt.Errorf("workloadidentity: parse jwks: %w", err)
	}
	j.raw, j.kf, j.fetchedAt = raw, kf, j.now()
	return nil
}

// Keyfunc resolves a token's signing key, refetching the set when the kid is
// unknown (key rotation) at most once per jwksMinRefetch.
func (j *K8sJWKS) Keyfunc(token *jwt.Token) (any, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	if j.kf == nil {
		if err := j.refresh(context.Background()); err != nil {
			return nil, err
		}
	}
	key, err := j.kf.Keyfunc(token)
	if err == nil || !errors.Is(err, keyfunc.ErrKeyfunc) {
		return key, err
	}
	if j.now().Sub(j.fetchedAt) < jwksMinRefetch {
		return nil, err
	}
	if rerr := j.refresh(context.Background()); rerr != nil {
		return nil, rerr
	}
	return j.kf.Keyfunc(token)
}

// IssuerJWKs returns every current signing key as a JWK. Hydra's trust
// registration takes one key per grant, so TrustSynchronizer registers a grant
// per key and follows the set as the API server rotates keys.
func (j *K8sJWKS) IssuerJWKs(ctx context.Context) ([]json.RawMessage, error) {
	raw, err := j.fetch(ctx)
	if err != nil {
		return nil, err
	}
	var set struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := json.Unmarshal(raw, &set); err != nil {
		return nil, fmt.Errorf("workloadidentity: parse jwks: %w", err)
	}
	if len(set.Keys) == 0 {
		return nil, errors.New("workloadidentity: jwks has no keys")
	}
	return set.Keys, nil
}
