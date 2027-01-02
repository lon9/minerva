package workloadidentity

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubJWKSource struct {
	jwks []json.RawMessage
	err  error
}

func (s stubJWKSource) IssuerJWKs(context.Context, string) ([]json.RawMessage, error) {
	return s.jwks, s.err
}

func jwkSet(raws ...string) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(raws))
	for _, r := range raws {
		out = append(out, json.RawMessage(r))
	}
	return out
}

func TestHydraTrust_Trust(t *testing.T) {
	t.Run("registers a subject-scoped grant for the issuer and returns the grant id", func(t *testing.T) {
		// Arrange
		var body map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, http.MethodPost, r.Method)
			require.Equal(t, "/admin/trust/grants/jwt-bearer/issuers", r.URL.Path)
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"grant-1"}`))
		}))
		defer srv.Close()
		tr := NewHydraTrust(srv.Client(), srv.URL, stubJWKSource{jwks: jwkSet(`{"kty":"RSA","kid":"k1"}`)})

		// Act
		id, err := tr.Trust(context.Background(), "https://k8s", "system:serviceaccount:ns:app")

		// Assert
		require.NoError(t, err)
		assert.Equal(t, "grant-1", id)
		assert.Equal(t, "https://k8s", body["issuer"])
		assert.Equal(t, "system:serviceaccount:ns:app", body["subject"])
		assert.Equal(t, false, body["allow_any_subject"])
		assert.Equal(t, map[string]any{"kty": "RSA", "kid": "k1"}, body["jwk"])
		assert.NotEmpty(t, body["expires_at"])
		assert.NotEmpty(t, body["scope"])
	})

	t.Run("returns an error when the issuer key cannot be fetched", func(t *testing.T) {
		tr := NewHydraTrust(http.DefaultClient, "http://unused", stubJWKSource{err: errors.New("boom")})

		_, err := tr.Trust(context.Background(), "i", "s")

		require.ErrorContains(t, err, "boom")
	})

	t.Run("returns an error on a non-2xx response", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusConflict)
		}))
		defer srv.Close()
		tr := NewHydraTrust(srv.Client(), srv.URL, stubJWKSource{jwks: jwkSet(`{}`)})

		_, err := tr.Trust(context.Background(), "i", "s")

		require.ErrorContains(t, err, "409")
	})
}

// Hydra answers 409 to all but one of the requests that bring the same new key at once
// (e2e: TestHydraTrust_RealHydraAcceptsConcurrentFirstGrantsOfAKey).
func TestHydraTrust_TrustKey_RetriesOnceAfterAConflict(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		bodies = append(bodies, string(b))
		if len(bodies) == 1 {
			w.WriteHeader(http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"grant-2"}`))
	}))
	defer srv.Close()
	tr := NewHydraTrust(srv.Client(), srv.URL, nil)

	id, err := tr.TrustKey(context.Background(), "i", "s", json.RawMessage(`{"kid":"k"}`))

	require.NoError(t, err)
	assert.Equal(t, "grant-2", id)
	require.Len(t, bodies, 2)
	assert.Equal(t, bodies[0], bodies[1], "the retry must send the same grant")
}

func TestHydraTrust_Trust_RegistersOneGrantPerSigningKey(t *testing.T) {
	t.Run("registers every key in the set and returns the first grant id", func(t *testing.T) {
		// Arrange
		var kids []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				JWK struct {
					Kid string `json:"kid"`
				} `json:"jwk"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			kids = append(kids, body.JWK.Kid)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"grant-` + body.JWK.Kid + `"}`))
		}))
		defer srv.Close()
		tr := NewHydraTrust(srv.Client(), srv.URL, stubJWKSource{jwks: jwkSet(`{"kid":"k1"}`, `{"kid":"k2"}`)})

		// Act
		id, err := tr.Trust(context.Background(), "https://k8s", "sub")

		// Assert
		require.NoError(t, err)
		assert.Equal(t, "grant-k1", id)
		assert.Equal(t, []string{"k1", "k2"}, kids)
	})

	t.Run("revokes the grants it already created when a later key fails", func(t *testing.T) {
		// Arrange
		var deleted []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodDelete {
				deleted = append(deleted, r.URL.Path)
				w.WriteHeader(http.StatusNoContent)
				return
			}
			var body struct {
				JWK struct {
					Kid string `json:"kid"`
				} `json:"jwk"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			if body.JWK.Kid == "k2" {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"grant-k1"}`))
		}))
		defer srv.Close()
		tr := NewHydraTrust(srv.Client(), srv.URL, stubJWKSource{jwks: jwkSet(`{"kid":"k1"}`, `{"kid":"k2"}`)})

		// Act
		_, err := tr.Trust(context.Background(), "https://k8s", "sub")

		// Assert
		require.ErrorContains(t, err, "500")
		assert.Equal(t, []string{"/admin/trust/grants/jwt-bearer/issuers/grant-k1"}, deleted)
	})
}

func TestHydraTrust_ListGrants(t *testing.T) {
	t.Run("returns only workload identity grants of the issuer across pages", func(t *testing.T) {
		// Arrange
		var queries []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, http.MethodGet, r.Method)
			require.Equal(t, "/admin/trust/grants/jwt-bearer/issuers", r.URL.Path)
			require.Equal(t, "https://k8s", r.URL.Query().Get("issuer"))
			queries = append(queries, r.URL.RawQuery)
			switch r.URL.Query().Get("offset") {
			case "0":
				_, _ = w.Write([]byte(`[
					{"id":"g1","subject":"a","scope":["workload_identity"],"public_key":{"kid":"k1"}},
					{"id":"other","subject":"b","scope":["something-else"],"public_key":{"kid":"k1"}}]`))
			default:
				_, _ = w.Write([]byte(`[{"id":"g2","subject":"a","scope":["workload_identity"],"public_key":{"kid":"k2"}}]`))
			}
		}))
		defer srv.Close()
		tr := NewHydraTrust(srv.Client(), srv.URL, stubJWKSource{})
		tr.pageSize = 2

		// Act
		grants, err := tr.ListGrants(context.Background(), "https://k8s")

		// Assert
		require.NoError(t, err)
		assert.Equal(t, []TrustGrant{
			{ID: "g1", Subject: "a", KeyID: "k1"},
			{ID: "g2", Subject: "a", KeyID: "k2"},
		}, grants)
		assert.Len(t, queries, 2)
	})

	t.Run("returns an error on a non-200 response", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()
		tr := NewHydraTrust(srv.Client(), srv.URL, stubJWKSource{})

		_, err := tr.ListGrants(context.Background(), "i")

		require.ErrorContains(t, err, "500")
	})
}

func TestHydraTrust_Revoke(t *testing.T) {
	t.Run("deletes the grant by id", func(t *testing.T) {
		var gotPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, http.MethodDelete, r.Method)
			gotPath = r.URL.Path
			w.WriteHeader(http.StatusNoContent)
		}))
		defer srv.Close()
		tr := NewHydraTrust(srv.Client(), srv.URL, stubJWKSource{})

		require.NoError(t, tr.Revoke(context.Background(), "grant-1"))
		assert.Equal(t, "/admin/trust/grants/jwt-bearer/issuers/grant-1", gotPath)
	})

	t.Run("treats a missing grant as already revoked", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()
		tr := NewHydraTrust(srv.Client(), srv.URL, stubJWKSource{})

		require.NoError(t, tr.Revoke(context.Background(), "gone"))
	})

	t.Run("returns an error on a server failure", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()
		tr := NewHydraTrust(srv.Client(), srv.URL, stubJWKSource{})

		require.ErrorContains(t, tr.Revoke(context.Background(), "g"), "500")
	})
}
