package workloadidentity

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func jwkOf(t *testing.T, key *rsa.PrivateKey, kid string) map[string]string {
	t.Helper()
	e := big.NewInt(int64(key.E)).Bytes()
	return map[string]string{
		"kty": "RSA", "alg": "RS256", "use": "sig", "kid": kid,
		"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(e),
	}
}

func signWith(t *testing.T, key *rsa.PrivateKey, kid string) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Issuer: "https://k8s", Subject: "s", Audience: jwt.ClaimStrings{"aud"},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	})
	tok.Header["kid"] = kid
	s, err := tok.SignedString(key)
	require.NoError(t, err)
	return s
}

func newKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	return k
}

// jwksServer serves whatever keys the returned setter last installed.
func jwksServer(t *testing.T, fetches *atomic.Int32, keys *atomic.Value) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetches.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": keys.Load()})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestK8sJWKS_Keyfunc(t *testing.T) {
	t.Run("verifies a token signed by a published key", func(t *testing.T) {
		// Arrange
		key := newKey(t)
		var fetches atomic.Int32
		var keys atomic.Value
		keys.Store([]map[string]string{jwkOf(t, key, "k1")})
		srv := jwksServer(t, &fetches, &keys)
		j := NewK8sJWKS(srv.Client(), srv.URL)
		v := NewTokenVerifier(TokenVerifierConfig{Keyfunc: j.Keyfunc, Issuer: "https://k8s", Audience: "aud"})

		// Act
		got, err := v.Verify(signWith(t, key, "k1"))

		// Assert
		require.NoError(t, err)
		assert.Equal(t, "s", got.Subject)
	})

	t.Run("refetches once when the kid is unknown so key rotation is followed", func(t *testing.T) {
		oldKey, newK := newKey(t), newKey(t)
		var fetches atomic.Int32
		var keys atomic.Value
		keys.Store([]map[string]string{jwkOf(t, oldKey, "old")})
		srv := jwksServer(t, &fetches, &keys)
		j := NewK8sJWKS(srv.Client(), srv.URL)
		v := NewTokenVerifier(TokenVerifierConfig{Keyfunc: j.Keyfunc, Issuer: "https://k8s", Audience: "aud"})
		_, err := v.Verify(signWith(t, oldKey, "old"))
		require.NoError(t, err)

		keys.Store([]map[string]string{jwkOf(t, newK, "new")})
		j.now = func() time.Time { return time.Now().Add(time.Hour) }
		_, err = v.Verify(signWith(t, newK, "new"))

		require.NoError(t, err)
	})

	t.Run("rejects a token whose kid never appears and does not refetch on every call", func(t *testing.T) {
		key, attacker := newKey(t), newKey(t)
		var fetches atomic.Int32
		var keys atomic.Value
		keys.Store([]map[string]string{jwkOf(t, key, "k1")})
		srv := jwksServer(t, &fetches, &keys)
		j := NewK8sJWKS(srv.Client(), srv.URL)
		v := NewTokenVerifier(TokenVerifierConfig{Keyfunc: j.Keyfunc, Issuer: "https://k8s", Audience: "aud"})
		bad := signWith(t, attacker, "evil")

		_, err1 := v.Verify(bad)
		_, err2 := v.Verify(bad)
		_, err3 := v.Verify(bad)

		require.ErrorIs(t, err1, ErrInvalidToken)
		require.ErrorIs(t, err2, ErrInvalidToken)
		require.ErrorIs(t, err3, ErrInvalidToken)
		assert.LessOrEqual(t, fetches.Load(), int32(2))
	})
}

func TestK8sJWKS_IssuerJWKs(t *testing.T) {
	t.Run("returns every signing key in the set as a JWK", func(t *testing.T) {
		old, current := newKey(t), newKey(t)
		var fetches atomic.Int32
		var keys atomic.Value
		keys.Store([]map[string]string{jwkOf(t, old, "k1"), jwkOf(t, current, "k2")})
		srv := jwksServer(t, &fetches, &keys)

		raws, err := NewK8sJWKS(srv.Client(), srv.URL).IssuerJWKs(context.Background())

		require.NoError(t, err)
		require.Len(t, raws, 2)
		var kids []string
		for _, raw := range raws {
			var got map[string]string
			require.NoError(t, json.Unmarshal(raw, &got))
			kids = append(kids, got["kid"])
		}
		assert.Equal(t, []string{"k1", "k2"}, kids)
	})

	t.Run("returns an error when the endpoint fails", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		defer srv.Close()

		_, err := NewK8sJWKS(srv.Client(), srv.URL).IssuerJWKs(context.Background())

		require.ErrorContains(t, err, "403")
	})

	t.Run("returns an error when the key set is empty", func(t *testing.T) {
		var fetches atomic.Int32
		var keys atomic.Value
		keys.Store([]map[string]string{})
		srv := jwksServer(t, &fetches, &keys)

		_, err := NewK8sJWKS(srv.Client(), srv.URL).IssuerJWKs(context.Background())

		require.ErrorContains(t, err, "no keys")
	})
}

// TestK8sJWKS_Keyfunc_BacksOffAfterAFailedFetch guards the unauthenticated
// exchange path: while the JWKS endpoint is down, repeated calls must not each
// hit it (and queue behind the lock) - one attempt per jwksMinRefetch.
func TestK8sJWKS_Keyfunc_BacksOffAfterAFailedFetch(t *testing.T) {
	// Arrange
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	now := time.Now()
	j := NewK8sJWKS(srv.Client(), srv.URL)
	j.now = func() time.Time { return now }
	tok := &jwt.Token{Header: map[string]any{"kid": "k1"}}

	// Act
	_, err1 := j.Keyfunc(tok)
	_, err2 := j.Keyfunc(tok)
	now = now.Add(jwksMinRefetch + time.Second)
	_, err3 := j.Keyfunc(tok)

	// Assert
	require.Error(t, err1)
	require.Error(t, err2)
	require.Error(t, err3)
	assert.EqualValues(t, 2, hits.Load(), "one fetch per backoff window, not one per call")
}
