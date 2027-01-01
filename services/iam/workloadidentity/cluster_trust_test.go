package workloadidentity

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/clustertrust"
)

func trustClaims(issuer, audience string) jwt.MapClaims {
	claims := claimsFor(issuer)
	claims["aud"] = []string{audience}
	return claims
}

func newTrustChecker(clusters ...clusterFixture) *ClusterTrustChecker {
	issuers := make([]ClusterIssuer, len(clusters))
	for i, c := range clusters {
		issuers[i] = c.info
		issuers[i].ClusterID = []string{"w3", "w4"}[i]
	}
	registry := NewIssuerRegistry(&fakeIssuerLister{issuers: issuers}, nil, AllowInsecureJWKS())
	registry.now = time.Now
	return NewClusterTrustChecker(registry)
}

func TestClusterTrustChecker_NamesTheClusterWhoseKeySignedTheToken(t *testing.T) {
	a := newClusterFixture(t, "https://oidc.a.example")
	b := newClusterFixture(t, "https://oidc.b.example")
	checker := newTrustChecker(a, b)

	got, err := checker.Check(context.Background(), b.signer(t, trustClaims(b.issuer, clustertrust.Audience)))

	require.NoError(t, err)
	assert.Equal(t, ClusterTrust{ClusterID: "w4", Subject: testSubject}, got)
}

func TestClusterTrustChecker_RejectsAndSaysWhy(t *testing.T) {
	a := newClusterFixture(t, "https://oidc.a.example")
	b := newClusterFixture(t, "https://oidc.b.example")
	for name, tc := range map[string]struct{ token, why string }{
		"an issuer that is not registered": {b.signer(t, trustClaims(b.issuer, clustertrust.Audience)), "unknown issuer"},
		"another cluster's key":            {b.signer(t, trustClaims(a.issuer, clustertrust.Audience)), "signature"},
		// A token that the exchange or an image pull would accept is not one
		// that this check takes.
		"the audience of the exchange": {a.signer(t, trustClaims(a.issuer, testAudience)), "audience"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := newTrustChecker(a).Check(context.Background(), tc.token)

			require.ErrorIs(t, err, ErrUnauthenticated)
			assert.True(t, strings.Contains(err.Error(), tc.why), "%v, want %q", err, tc.why)
		})
	}
}

func TestClusterTrustChecker_ReportsAClusterListItCannotRead(t *testing.T) {
	a := newClusterFixture(t, "https://oidc.a.example")
	registry := NewIssuerRegistry(&fakeIssuerLister{err: errors.New("project-admin is down")}, nil)

	_, err := NewClusterTrustChecker(registry).Check(context.Background(),
		a.signer(t, trustClaims(a.issuer, clustertrust.Audience)))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "project-admin is down")
}
