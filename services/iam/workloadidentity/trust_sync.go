package workloadidentity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// syncBindings lists the bindings whose subjects Hydra should trust.
type syncBindings interface {
	ListByIssuer(ctx context.Context, issuer string) ([]Binding, error)
}

// syncTrust is the slice of HydraTrust the synchronizer drives.
type syncTrust interface {
	ListGrants(ctx context.Context, issuer string) ([]TrustGrant, error)
	TrustKey(ctx context.Context, issuer, subject string, jwk json.RawMessage) (string, error)
	Revoke(ctx context.Context, grantID string) error
}

// TrustSynchronizer keeps Hydra's JWT Bearer grants matching the issuer's
// current signing keys (ADR-0067 addendum). Hydra holds one key per grant, so
// when the Kubernetes API server rotates keys the grants made at binding time
// go stale and Hydra would reject assertions signed by the new key. Each Sync
// adds the missing (subject, kid) grants and revokes those for kids that left
// the JWKS or subjects that no longer have a binding. It converges, so a failed
// run is simply repaired by the next one.
type TrustSynchronizer struct {
	bindings syncBindings
	trust    syncTrust
	jwks     IssuerKeySource
	issuer   string
}

func NewTrustSynchronizer(bindings syncBindings, trust syncTrust, jwks IssuerKeySource, issuer string) *TrustSynchronizer {
	return &TrustSynchronizer{bindings: bindings, trust: trust, jwks: jwks, issuer: issuer}
}

type grantKey struct{ subject, kid string }

// Sync reconciles once. Nothing is changed unless the JWKS, the bindings and
// Hydra's grant list were all read successfully: a partial view must never
// look like "every key is gone".
func (s *TrustSynchronizer) Sync(ctx context.Context) error {
	jwks, err := s.jwks.IssuerJWKs(ctx, s.issuer)
	if err != nil {
		return fmt.Errorf("workloadidentity: sync trust: fetch issuer keys: %w", err)
	}
	keysByKID, err := indexByKID(jwks)
	if err != nil {
		return err
	}
	bindings, err := s.bindings.ListByIssuer(ctx, s.issuer)
	if err != nil {
		return fmt.Errorf("workloadidentity: sync trust: list bindings: %w", err)
	}
	grants, err := s.trust.ListGrants(ctx, s.issuer)
	if err != nil {
		return fmt.Errorf("workloadidentity: sync trust: list grants: %w", err)
	}

	subjects := make(map[string]struct{}, len(bindings))
	for _, b := range bindings {
		subjects[b.Subject] = struct{}{}
	}
	have := make(map[grantKey]struct{}, len(grants))
	for _, g := range grants {
		have[grantKey{g.Subject, g.KeyID}] = struct{}{}
	}

	var errs []error
	for subject := range subjects {
		for kid, jwk := range keysByKID {
			if _, ok := have[grantKey{subject, kid}]; ok {
				continue
			}
			if _, err := s.trust.TrustKey(ctx, s.issuer, subject, jwk); err != nil {
				errs = append(errs, fmt.Errorf("trust %s key %s: %w", subject, kid, err))
			}
		}
	}
	for _, g := range grants {
		_, subjectBound := subjects[g.Subject]
		_, keyCurrent := keysByKID[g.KeyID]
		if subjectBound && keyCurrent {
			continue
		}
		if err := s.trust.Revoke(ctx, g.ID); err != nil {
			errs = append(errs, fmt.Errorf("revoke grant %s: %w", g.ID, err))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("workloadidentity: sync trust: %w", err)
	}
	return nil
}

func indexByKID(jwks []json.RawMessage) (map[string]json.RawMessage, error) {
	byKID := make(map[string]json.RawMessage, len(jwks))
	for _, jwk := range jwks {
		var k struct {
			Kid string `json:"kid"`
		}
		if err := json.Unmarshal(jwk, &k); err != nil || k.Kid == "" {
			return nil, errors.New("workloadidentity: sync trust: issuer key has no kid")
		}
		byKID[k.Kid] = jwk
	}
	return byKID, nil
}

// Run syncs once immediately and then every interval until ctx ends. Failures
// are logged and retried on the next tick.
func (s *TrustSynchronizer) Run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := s.Sync(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "workload identity trust sync failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// issuerSources lists the registered issuers with their key readers
// (*IssuerRegistry).
type issuerSources interface {
	Sources(ctx context.Context) ([]IssuerSource, error)
}

// ownKeys adapts one issuer's K8sJWKS to IssuerKeySource.
type ownKeys struct{ jwks *K8sJWKS }

func (o ownKeys) IssuerJWKs(ctx context.Context, _ string) ([]json.RawMessage, error) {
	return o.jwks.IssuerJWKs(ctx)
}

// MultiIssuerTrustSynchronizer runs a TrustSynchronizer for every workload
// cluster's issuer (ADR-0097). The cluster list is re-read on every Sync, so a
// newly registered cluster is picked up without a restart. One issuer's
// failure (say its JWKS endpoint is down) does not stop the others from
// converging; it is reported in the returned error.
type MultiIssuerTrustSynchronizer struct {
	bindings syncBindings
	trust    syncTrust
	sources  issuerSources
}

func NewMultiIssuerTrustSynchronizer(bindings syncBindings, trust syncTrust, sources issuerSources) *MultiIssuerTrustSynchronizer {
	return &MultiIssuerTrustSynchronizer{bindings: bindings, trust: trust, sources: sources}
}

// Sync reconciles every registered issuer once. If the cluster list cannot be
// read nothing is changed.
func (m *MultiIssuerTrustSynchronizer) Sync(ctx context.Context) error {
	sources, err := m.sources.Sources(ctx)
	if err != nil {
		return fmt.Errorf("workloadidentity: sync trust: list issuers: %w", err)
	}
	var errs []error
	for _, src := range sources {
		one := NewTrustSynchronizer(m.bindings, m.trust, ownKeys{src.JWKS}, src.Issuer)
		if err := one.Sync(ctx); err != nil {
			errs = append(errs, fmt.Errorf("issuer %s: %w", src.Issuer, err))
		}
	}
	return errors.Join(errs...)
}

// Run syncs once immediately and then every interval until ctx ends.
// Failures are logged and retried on the next tick.
func (m *MultiIssuerTrustSynchronizer) Run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := m.Sync(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "workload identity trust sync failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
