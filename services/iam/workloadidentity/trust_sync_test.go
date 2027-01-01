package workloadidentity

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const syncIssuer = "https://k8s"

type fakeSyncBindings struct {
	bindings []Binding
	err      error
}

func (f fakeSyncBindings) ListByIssuer(context.Context, string) ([]Binding, error) {
	return f.bindings, f.err
}

type fakeSyncTrust struct {
	grants    []TrustGrant
	listErr   error
	trustErrs map[string]error // keyed by subject/kid

	trusted []string // subject/kid
	revoked []string // grant ids
}

func (f *fakeSyncTrust) ListGrants(context.Context, string) ([]TrustGrant, error) {
	return f.grants, f.listErr
}

func (f *fakeSyncTrust) TrustKey(_ context.Context, _, subject string, jwk json.RawMessage) (string, error) {
	var k struct {
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(jwk, &k); err != nil {
		return "", err
	}
	key := subject + "/" + k.Kid
	if err := f.trustErrs[key]; err != nil {
		return "", err
	}
	f.trusted = append(f.trusted, key)
	return "new-" + key, nil
}

func (f *fakeSyncTrust) Revoke(_ context.Context, grantID string) error {
	f.revoked = append(f.revoked, grantID)
	return nil
}

func bound(subjects ...string) fakeSyncBindings {
	var bs []Binding
	for _, s := range subjects {
		bs = append(bs, Binding{Issuer: syncIssuer, Subject: s})
	}
	return fakeSyncBindings{bindings: bs}
}

func TestTrustSynchronizer_Sync(t *testing.T) {
	t.Run("registers a grant for every bound subject and current key that has none", func(t *testing.T) {
		// Arrange
		trust := &fakeSyncTrust{grants: []TrustGrant{{ID: "g1", Subject: "a", KeyID: "k1"}}}
		s := NewTrustSynchronizer(bound("a", "b"), trust, stubJWKSource{jwks: jwkSet(`{"kid":"k1"}`, `{"kid":"k2"}`)}, syncIssuer)

		// Act
		err := s.Sync(context.Background())

		// Assert
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"a/k2", "b/k1", "b/k2"}, trust.trusted)
		assert.Empty(t, trust.revoked)
	})

	t.Run("revokes grants for keys that left the JWKS", func(t *testing.T) {
		// Arrange
		trust := &fakeSyncTrust{grants: []TrustGrant{
			{ID: "old", Subject: "a", KeyID: "k1"},
			{ID: "cur", Subject: "a", KeyID: "k2"},
		}}
		s := NewTrustSynchronizer(bound("a"), trust, stubJWKSource{jwks: jwkSet(`{"kid":"k2"}`)}, syncIssuer)

		// Act
		err := s.Sync(context.Background())

		// Assert
		require.NoError(t, err)
		assert.Equal(t, []string{"old"}, trust.revoked)
		assert.Empty(t, trust.trusted)
	})

	t.Run("revokes grants whose subject no longer has a binding", func(t *testing.T) {
		// Arrange
		trust := &fakeSyncTrust{grants: []TrustGrant{{ID: "orphan", Subject: "gone", KeyID: "k1"}}}
		s := NewTrustSynchronizer(bound(), trust, stubJWKSource{jwks: jwkSet(`{"kid":"k1"}`)}, syncIssuer)

		// Act
		err := s.Sync(context.Background())

		// Assert
		require.NoError(t, err)
		assert.Equal(t, []string{"orphan"}, trust.revoked)
	})

	t.Run("changes nothing when grants already match", func(t *testing.T) {
		// Arrange
		trust := &fakeSyncTrust{grants: []TrustGrant{{ID: "g1", Subject: "a", KeyID: "k1"}}}
		s := NewTrustSynchronizer(bound("a"), trust, stubJWKSource{jwks: jwkSet(`{"kid":"k1"}`)}, syncIssuer)

		// Act
		err := s.Sync(context.Background())

		// Assert
		require.NoError(t, err)
		assert.Empty(t, trust.trusted)
		assert.Empty(t, trust.revoked)
	})

	t.Run("changes nothing when the JWKS cannot be fetched", func(t *testing.T) {
		// Arrange
		trust := &fakeSyncTrust{grants: []TrustGrant{{ID: "g1", Subject: "a", KeyID: "k1"}}}
		s := NewTrustSynchronizer(bound("a"), trust, stubJWKSource{err: errors.New("jwks down")}, syncIssuer)

		// Act
		err := s.Sync(context.Background())

		// Assert
		require.ErrorContains(t, err, "jwks down")
		assert.Empty(t, trust.revoked)
		assert.Empty(t, trust.trusted)
	})

	t.Run("does not revoke anything when a key in the JWKS has no kid", func(t *testing.T) {
		// Arrange: without a kid we cannot tell which grants are current.
		trust := &fakeSyncTrust{grants: []TrustGrant{{ID: "g1", Subject: "a", KeyID: "k1"}}}
		s := NewTrustSynchronizer(bound("a"), trust, stubJWKSource{jwks: jwkSet(`{"kty":"RSA"}`)}, syncIssuer)

		// Act
		err := s.Sync(context.Background())

		// Assert
		require.ErrorContains(t, err, "kid")
		assert.Empty(t, trust.revoked)
	})

	t.Run("changes nothing when the bindings cannot be listed", func(t *testing.T) {
		// Arrange
		trust := &fakeSyncTrust{grants: []TrustGrant{{ID: "g1", Subject: "a", KeyID: "k1"}}}
		s := NewTrustSynchronizer(fakeSyncBindings{err: errors.New("db down")}, trust, stubJWKSource{jwks: jwkSet(`{"kid":"k1"}`)}, syncIssuer)

		// Act
		err := s.Sync(context.Background())

		// Assert
		require.ErrorContains(t, err, "db down")
		assert.Empty(t, trust.revoked)
	})

	t.Run("keeps going past a failed registration, still revokes stale grants and reports the failure", func(t *testing.T) {
		// Arrange
		trust := &fakeSyncTrust{
			grants:    []TrustGrant{{ID: "old", Subject: "a", KeyID: "k0"}},
			trustErrs: map[string]error{"a/k1": errors.New("hydra 500")},
		}
		s := NewTrustSynchronizer(bound("a", "b"), trust, stubJWKSource{jwks: jwkSet(`{"kid":"k1"}`)}, syncIssuer)

		// Act
		err := s.Sync(context.Background())

		// Assert
		require.ErrorContains(t, err, "hydra 500")
		assert.Equal(t, []string{"b/k1"}, trust.trusted)
		assert.Equal(t, []string{"old"}, trust.revoked)
	})
}

// perIssuerBindings returns the bindings of the issuer it is asked about.
type perIssuerBindings map[string][]Binding

func (p perIssuerBindings) ListByIssuer(_ context.Context, issuer string) ([]Binding, error) {
	return p[issuer], nil
}

// perIssuerTrust records grants per issuer and serves no existing grants.
type perIssuerTrust struct {
	trusted []string // issuer|subject/kid
}

func (p *perIssuerTrust) ListGrants(context.Context, string) ([]TrustGrant, error) { return nil, nil }

func (p *perIssuerTrust) TrustKey(_ context.Context, issuer, subject string, jwk json.RawMessage) (string, error) {
	var k struct {
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(jwk, &k); err != nil {
		return "", err
	}
	p.trusted = append(p.trusted, issuer+"|"+subject+"/"+k.Kid)
	return "g", nil
}

func (p *perIssuerTrust) Revoke(context.Context, string) error { return nil }

type fakeIssuerSources struct {
	sources []IssuerSource
	err     error
}

func (f fakeIssuerSources) Sources(context.Context) ([]IssuerSource, error) { return f.sources, f.err }

func TestMultiIssuerTrustSynchronizer_SyncsEveryRegisteredIssuerWithItsOwnBindingsAndKeys(t *testing.T) {
	// Arrange
	a := newClusterFixture(t, "https://oidc.a.example")
	b := newClusterFixture(t, "https://oidc.b.example")
	reg := NewIssuerRegistry(&fakeIssuerLister{issuers: []ClusterIssuer{a.info, b.info}}, nil, AllowInsecureJWKS())
	trust := &perIssuerTrust{}
	bindings := perIssuerBindings{
		a.issuer: {{Issuer: a.issuer, Subject: "sa-a"}},
		b.issuer: {{Issuer: b.issuer, Subject: "sa-b"}},
	}
	s := NewMultiIssuerTrustSynchronizer(bindings, trust, reg)

	// Act
	err := s.Sync(context.Background())

	// Assert
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{a.issuer + "|sa-a/k1", b.issuer + "|sa-b/k1"}, trust.trusted)
}

func TestMultiIssuerTrustSynchronizer_KeepsSyncingTheOtherIssuersWhenOneFails(t *testing.T) {
	// Arrange: cluster A's JWKS endpoint is down; B must still converge.
	a := newClusterFixture(t, "https://oidc.a.example")
	b := newClusterFixture(t, "https://oidc.b.example")
	a.info.JWKSURL = "http://127.0.0.1:1/unreachable"
	reg := NewIssuerRegistry(&fakeIssuerLister{issuers: []ClusterIssuer{a.info, b.info}}, nil, AllowInsecureJWKS())
	trust := &perIssuerTrust{}
	bindings := perIssuerBindings{
		a.issuer: {{Issuer: a.issuer, Subject: "sa-a"}},
		b.issuer: {{Issuer: b.issuer, Subject: "sa-b"}},
	}
	s := NewMultiIssuerTrustSynchronizer(bindings, trust, reg)

	// Act
	err := s.Sync(context.Background())

	// Assert
	require.Error(t, err, "the failed issuer is reported")
	assert.Equal(t, []string{b.issuer + "|sa-b/k1"}, trust.trusted)
}

func TestMultiIssuerTrustSynchronizer_ChangesNothingWhenTheClusterListCannotBeRead(t *testing.T) {
	// Arrange
	trust := &perIssuerTrust{}
	s := NewMultiIssuerTrustSynchronizer(perIssuerBindings{}, trust, fakeIssuerSources{err: errors.New("project service down")})

	// Act
	err := s.Sync(context.Background())

	// Assert
	require.Error(t, err)
	assert.Empty(t, trust.trusted)
}
