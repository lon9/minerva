package workloadidentity

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeIssuerLister struct {
	mu      sync.Mutex
	issuers []ClusterIssuer
	err     error
	calls   atomic.Int32
}

func (f *fakeIssuerLister) ListClusterIssuers(context.Context) ([]ClusterIssuer, error) {
	f.calls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.issuers, f.err
}

func (f *fakeIssuerLister) set(issuers ...ClusterIssuer) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.issuers = issuers
}

// clusterFixture is one workload cluster: its own issuer URL, signing key and
// JWKS endpoint.
type clusterFixture struct {
	issuer string
	signer func(t *testing.T, claims jwt.MapClaims) string
	info   ClusterIssuer
}

func newClusterFixture(t *testing.T, issuer string) clusterFixture {
	t.Helper()
	key := newKey(t)
	var fetches atomic.Int32
	var keys atomic.Value
	keys.Store([]map[string]string{jwkOf(t, key, "k1")})
	srv := jwksServer(t, &fetches, &keys)
	return clusterFixture{
		issuer: issuer,
		info:   ClusterIssuer{Issuer: issuer, JWKSURL: srv.URL},
		signer: func(t *testing.T, claims jwt.MapClaims) string {
			tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
			tok.Header["kid"] = "k1"
			s, err := tok.SignedString(key)
			require.NoError(t, err)
			return s
		},
	}
}

func claimsFor(issuer string) jwt.MapClaims {
	return jwt.MapClaims{
		"iss": issuer, "aud": []string{testAudience}, "sub": testSubject,
		"exp": time.Now().Add(time.Hour).Unix(),
	}
}

func newMultiVerifier(lister *fakeIssuerLister, now func() time.Time) *MultiIssuerVerifier {
	reg := NewIssuerRegistry(lister, nil, AllowInsecureJWKS())
	reg.now = now
	return NewMultiIssuerVerifier(reg, testAudience)
}

func TestMultiIssuerVerifier_VerifiesTokensFromEachRegisteredCluster(t *testing.T) {
	// Arrange
	a := newClusterFixture(t, "https://oidc.a.example")
	b := newClusterFixture(t, "https://oidc.b.example")
	lister := &fakeIssuerLister{issuers: []ClusterIssuer{a.info, b.info}}
	v := newMultiVerifier(lister, time.Now)

	// Act
	gotA, errA := v.Verify(a.signer(t, claimsFor(a.issuer)))
	gotB, errB := v.Verify(b.signer(t, claimsFor(b.issuer)))

	// Assert
	require.NoError(t, errA)
	require.NoError(t, errB)
	assert.Equal(t, a.issuer, gotA.Issuer)
	assert.Equal(t, b.issuer, gotB.Issuer)
	assert.Equal(t, testSubject, gotA.Subject)
}

func TestMultiIssuerVerifier_RejectsATokenSignedByAnotherClustersKey(t *testing.T) {
	// Arrange: a token claiming cluster A's issuer but signed with B's key.
	a := newClusterFixture(t, "https://oidc.a.example")
	b := newClusterFixture(t, "https://oidc.b.example")
	v := newMultiVerifier(&fakeIssuerLister{issuers: []ClusterIssuer{a.info, b.info}}, time.Now)

	// Act
	_, err := v.Verify(b.signer(t, claimsFor(a.issuer)))

	// Assert
	assert.ErrorIs(t, err, ErrInvalidToken)
}

func TestMultiIssuerVerifier_RejectsUnregisteredIssuersAndMalformedTokens(t *testing.T) {
	a := newClusterFixture(t, "https://oidc.a.example")
	rogue := newClusterFixture(t, "https://rogue.example")
	tests := map[string]string{
		"unregistered issuer": rogue.signer(t, claimsFor(rogue.issuer)),
		"missing iss":         a.signer(t, jwt.MapClaims{"aud": []string{testAudience}, "sub": testSubject, "exp": time.Now().Add(time.Hour).Unix()}),
		"not a jwt":           "garbage",
	}
	for name, token := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			v := newMultiVerifier(&fakeIssuerLister{issuers: []ClusterIssuer{a.info}}, time.Now)

			// Act
			_, err := v.Verify(token)

			// Assert
			assert.ErrorIs(t, err, ErrInvalidToken)
		})
	}
}

func TestMultiIssuerVerifier_RejectsWrongAudience(t *testing.T) {
	// Arrange
	a := newClusterFixture(t, "https://oidc.a.example")
	v := newMultiVerifier(&fakeIssuerLister{issuers: []ClusterIssuer{a.info}}, time.Now)
	claims := claimsFor(a.issuer)
	claims["aud"] = []string{"someone-else"}

	// Act
	_, err := v.Verify(a.signer(t, claims))

	// Assert
	assert.ErrorIs(t, err, ErrInvalidToken)
}

func TestIssuerRegistry_PicksUpANewClusterOnDemandButThrottlesRefreshes(t *testing.T) {
	// Arrange
	a := newClusterFixture(t, "https://oidc.a.example")
	b := newClusterFixture(t, "https://oidc.b.example")
	lister := &fakeIssuerLister{issuers: []ClusterIssuer{a.info}}
	now := time.Now()
	v := newMultiVerifier(lister, func() time.Time { return now })
	_, err := v.Verify(a.signer(t, claimsFor(a.issuer)))
	require.NoError(t, err)
	lister.set(a.info, b.info)

	// Act + Assert: within the throttle window the new cluster is unknown, and
	// repeated probes do not hit the lister again.
	callsBefore := lister.calls.Load()
	_, err = v.Verify(b.signer(t, claimsFor(b.issuer)))
	assert.ErrorIs(t, err, ErrInvalidToken)
	_, err = v.Verify(b.signer(t, claimsFor(b.issuer)))
	assert.ErrorIs(t, err, ErrInvalidToken)
	assert.Equal(t, callsBefore, lister.calls.Load(), "unknown issuers must not trigger a lookup storm")

	// After the throttle window the cluster list is re-read and B verifies.
	now = now.Add(issuerRefreshMinInterval + time.Second)
	_, err = v.Verify(b.signer(t, claimsFor(b.issuer)))
	assert.NoError(t, err)
}

func TestIssuerRegistry_ReportsListerFailuresAsInvalidTokenWithoutCachingThem(t *testing.T) {
	// Arrange
	a := newClusterFixture(t, "https://oidc.a.example")
	lister := &fakeIssuerLister{err: errors.New("project service down")}
	now := time.Now()
	v := newMultiVerifier(lister, func() time.Time { return now })

	// Act
	_, err := v.Verify(a.signer(t, claimsFor(a.issuer)))

	// Assert
	assert.ErrorIs(t, err, ErrInvalidToken)

	// Recovery after the throttle window.
	lister.mu.Lock()
	lister.err, lister.issuers = nil, []ClusterIssuer{a.info}
	lister.mu.Unlock()
	now = now.Add(issuerRefreshMinInterval + time.Second)
	_, err = v.Verify(a.signer(t, claimsFor(a.issuer)))
	assert.NoError(t, err)
}

func TestIssuerRegistry_IssuerForClusterResolvesTheRegisteredIssuer(t *testing.T) {
	// Arrange
	reg := NewIssuerRegistry(&fakeIssuerLister{issuers: []ClusterIssuer{
		{ClusterID: "east", Issuer: "https://oidc.east", JWKSURL: "http://east/jwks"},
		{ClusterID: "west", Issuer: "https://oidc.west", JWKSURL: "http://west/jwks"},
	}}, nil, AllowInsecureJWKS())

	// Act
	got, err := reg.IssuerForCluster(context.Background(), "west")
	_, unknownErr := reg.IssuerForCluster(context.Background(), "nowhere")

	// Assert
	require.NoError(t, err)
	assert.Equal(t, "https://oidc.west", got)
	assert.ErrorIs(t, unknownErr, ErrUnknownCluster)
}

func TestIssuerRegistry_ClusterForIssuerResolvesTheRegisteredCluster(t *testing.T) {
	// Arrange
	reg := NewIssuerRegistry(&fakeIssuerLister{issuers: []ClusterIssuer{
		{ClusterID: "east", Issuer: "https://oidc.east", JWKSURL: "http://east/jwks"},
		{ClusterID: "west", Issuer: "https://oidc.west", JWKSURL: "http://west/jwks"},
	}}, nil, AllowInsecureJWKS())

	// Act
	got, err := reg.ClusterForIssuer(context.Background(), "https://oidc.west")
	_, unknownErr := reg.ClusterForIssuer(context.Background(), "https://nope")

	// Assert
	require.NoError(t, err)
	assert.Equal(t, "west", got)
	assert.ErrorIs(t, unknownErr, ErrUnknownCluster)
}

func TestIssuerRegistry_IssuerJWKsReadsTheKeysOfTheNamedIssuerOnly(t *testing.T) {
	// Arrange
	a := newClusterFixture(t, "https://oidc.a.example")
	b := newClusterFixture(t, "https://oidc.b.example")
	reg := NewIssuerRegistry(&fakeIssuerLister{issuers: []ClusterIssuer{a.info, b.info}}, nil, AllowInsecureJWKS())

	// Act
	keys, err := reg.IssuerJWKs(context.Background(), b.issuer)
	_, unknownErr := reg.IssuerJWKs(context.Background(), "https://nope")

	// Assert
	require.NoError(t, err)
	assert.Len(t, keys, 1)
	assert.Error(t, unknownErr)
}

func TestIssuerRegistry_SourcesListsEveryRegisteredIssuerWithItsKeys(t *testing.T) {
	// Arrange
	a := newClusterFixture(t, "https://oidc.a.example")
	b := newClusterFixture(t, "https://oidc.b.example")
	reg := NewIssuerRegistry(&fakeIssuerLister{issuers: []ClusterIssuer{a.info, b.info}}, nil, AllowInsecureJWKS())

	// Act
	sources, err := reg.Sources(context.Background())

	// Assert
	require.NoError(t, err)
	require.Len(t, sources, 2)
	assert.Equal(t, a.issuer, sources[0].Issuer)
	keys, err := sources[1].JWKS.IssuerJWKs(context.Background())
	require.NoError(t, err)
	assert.Len(t, keys, 1)
}

func TestIssuerRegistry_IgnoresAClusterWhoseJWKSURLIsNotHTTPSByDefault(t *testing.T) {
	// Arrange
	reg := NewIssuerRegistry(&fakeIssuerLister{issuers: []ClusterIssuer{
		{ClusterID: "east", Issuer: "https://oidc.east", JWKSURL: "https://east.example.test/openid/v1/jwks"},
		{ClusterID: "plain", Issuer: "https://oidc.plain", JWKSURL: "http://plain.example.test/openid/v1/jwks"},
		{ClusterID: "odd", Issuer: "https://oidc.odd", JWKSURL: "file:///etc/passwd"},
	}}, nil)

	// Act
	_, eastErr := reg.JWKSFor(context.Background(), "https://oidc.east")
	_, plainErr := reg.JWKSFor(context.Background(), "https://oidc.plain")
	_, oddErr := reg.JWKSFor(context.Background(), "https://oidc.odd")
	sources, sourcesErr := reg.Sources(context.Background())
	_, clusterErr := reg.IssuerForCluster(context.Background(), "plain")

	// Assert
	require.NoError(t, eastErr)
	assert.Error(t, plainErr, "a plain-HTTP JWKS URL must not make its issuer trusted")
	assert.Error(t, oddErr)
	require.NoError(t, sourcesErr)
	require.Len(t, sources, 1)
	assert.Equal(t, "https://oidc.east", sources[0].Issuer)
	assert.ErrorIs(t, clusterErr, ErrUnknownCluster)
}

func TestIssuerRegistry_AllowInsecureJWKSAcceptsPlainHTTPForDevelopment(t *testing.T) {
	// Arrange
	reg := NewIssuerRegistry(&fakeIssuerLister{issuers: []ClusterIssuer{
		{ClusterID: "plain", Issuer: "https://oidc.plain", JWKSURL: "http://plain.example.test/openid/v1/jwks"},
	}}, nil, AllowInsecureJWKS())

	// Act
	jwks, err := reg.JWKSFor(context.Background(), "https://oidc.plain")

	// Assert
	require.NoError(t, err)
	assert.NotNil(t, jwks)
}

// blockingLister answers the first call at once and holds every later one
// until release is closed.
type blockingLister struct {
	issuers []ClusterIssuer
	calls   atomic.Int32
	entered chan struct{}
	release chan struct{}
}

func (b *blockingLister) ListClusterIssuers(context.Context) ([]ClusterIssuer, error) {
	if b.calls.Add(1) > 1 {
		close(b.entered)
		<-b.release
	}
	return b.issuers, nil
}

func TestIssuerRegistry_AKnownIssuerIsNotBlockedByAListReadInFlight(t *testing.T) {
	// Arrange
	a := newClusterFixture(t, "https://oidc.a.example")
	lister := &blockingLister{issuers: []ClusterIssuer{a.info}, entered: make(chan struct{}), release: make(chan struct{})}
	reg := NewIssuerRegistry(lister, nil, AllowInsecureJWKS())
	var now atomic.Int64
	reg.now = func() time.Time { return time.Unix(now.Load(), 0) }
	_, err := reg.JWKSFor(context.Background(), a.issuer)
	require.NoError(t, err)
	now.Add(int64(issuerRefreshMinInterval / time.Second))
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = reg.JWKSFor(context.Background(), "https://oidc.unknown.example")
	}()
	<-lister.entered

	// Act
	found := make(chan error, 1)
	go func() {
		_, err := reg.JWKSFor(context.Background(), a.issuer)
		found <- err
	}()

	// Assert
	select {
	case err := <-found:
		assert.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Error("the known issuer waited for the list read")
	}
	close(lister.release)
	<-done
}
