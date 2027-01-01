package workloadidentity

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHydraExchanger_Exchange(t *testing.T) {
	t.Run("posts a jwt-bearer grant with client credentials and returns the access token", func(t *testing.T) {
		// Arrange
		var gotForm map[string]string
		var gotUser, gotPass string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, http.MethodPost, r.Method)
			require.Equal(t, "/oauth2/token", r.URL.Path)
			require.NoError(t, r.ParseForm())
			gotForm = map[string]string{
				"grant_type": r.PostForm.Get("grant_type"),
				"assertion":  r.PostForm.Get("assertion"),
				"audience":   r.PostForm.Get("audience"),
			}
			gotUser, gotPass, _ = r.BasicAuth()
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-1", "expires_in": 900, "token_type": "bearer"})
		}))
		defer srv.Close()
		ex := NewHydraExchanger(srv.Client(), srv.URL, "iam-admin", "s3cret", "minerva-gateway")

		// Act
		got, err := ex.Exchange(context.Background(), "projected.jwt", "sa-1")

		// Assert
		require.NoError(t, err)
		assert.Equal(t, AccessToken{Value: "at-1", ExpiresInSeconds: 900}, got)
		assert.Equal(t, "urn:ietf:params:oauth:grant-type:jwt-bearer", gotForm["grant_type"])
		assert.Equal(t, "projected.jwt", gotForm["assertion"])
		assert.Equal(t, "minerva-gateway", gotForm["audience"], "the exchanged token must be usable at the gateway, not carry the assertion's aud")
		assert.Equal(t, "iam-admin", gotUser)
		assert.Equal(t, "s3cret", gotPass)
	})

	t.Run("returns an error when hydra rejects the grant", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
		}))
		defer srv.Close()
		ex := NewHydraExchanger(srv.Client(), srv.URL, "c", "s", "minerva-gateway")

		_, err := ex.Exchange(context.Background(), "a", "sa-1")

		require.Error(t, err)
		assert.NotErrorIs(t, err, ErrUnauthenticated)
		assert.Contains(t, err.Error(), "400")
	})

	t.Run("maps a replayed assertion (jti_known) to ErrUnauthenticated", func(t *testing.T) {
		// Arrange: Hydra records each assertion jti once; reuse is the caller's fault.
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"jti_known","error_description":"The jti was already used."}`))
		}))
		defer srv.Close()
		ex := NewHydraExchanger(srv.Client(), srv.URL, "c", "s", "minerva-gateway")

		// Act
		_, err := ex.Exchange(context.Background(), "a", "sa-1")

		// Assert
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrUnauthenticated)
	})

	t.Run("returns an error when the response has no access token", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{}`))
		}))
		defer srv.Close()
		ex := NewHydraExchanger(srv.Client(), srv.URL, "c", "s", "minerva-gateway")

		_, err := ex.Exchange(context.Background(), "a", "sa-1")

		require.Error(t, err)
	})
}
