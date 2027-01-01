package build_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/build"
)

const (
	tokenProject = "11111111-2222-3333-4444-555555555555"
	tokenService = "registry.example.test"
)

// fakeJWT is an unsigned JWT whose payload carries the given access entries;
// the client only reads the payload and the registry verifies the signature.
func fakeJWT(t *testing.T, access []map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"access": access})
	require.NoError(t, err)
	enc := base64.RawURLEncoding
	return enc.EncodeToString([]byte(`{"alg":"ES256"}`)) + "." + enc.EncodeToString(payload) + ".sig"
}

func pushGrant(actions ...string) []map[string]any {
	return []map[string]any{{"type": "repository", "name": tokenProject + "/web", "actions": actions}}
}

func tokenClientFor(t *testing.T, handler http.HandlerFunc) *build.RegistryTokenClient {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &build.RegistryTokenClient{
		TokenURL: srv.URL, Service: tokenService, ClientID: "build-controller", ClientSecret: "s3cret", HTTPClient: srv.Client(),
	}
}

func respondToken(t *testing.T, token string) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, _ *http.Request) {
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"token": token, "expires_in": 300}))
	}
}

func TestRegistryTokenClient_requestsPullAndPushOnTheBuildRepositoryWithBasicAuth(t *testing.T) {
	var got *http.Request
	client := tokenClientFor(t, func(w http.ResponseWriter, r *http.Request) {
		got = r
		respondToken(t, fakeJWT(t, pushGrant("push")))(w, r)
	})

	token, err := client.IssuePushToken(context.Background(), tokenProject, "web")

	require.NoError(t, err)
	require.NotEmpty(t, token)
	require.Equal(t, http.MethodGet, got.Method)
	require.Equal(t, tokenService, got.URL.Query().Get("service"))
	require.Equal(t, []string{"repository:" + tokenProject + "/web:pull,push"}, got.URL.Query()["scope"])
	user, pass, ok := got.BasicAuth()
	require.True(t, ok)
	require.Equal(t, "build-controller", user)
	require.Equal(t, "s3cret", pass)
}

func TestRegistryTokenClient_failsWhenThePushActionWasNotGranted(t *testing.T) {
	for name, access := range map[string][]map[string]any{
		"empty actions (no role binding)": pushGrant(),
		"pull only":                       pushGrant("pull"),
		"another repository":              {{"type": "repository", "name": tokenProject + "/other", "actions": []string{"push"}}},
		"no access":                       nil,
	} {
		t.Run(name, func(t *testing.T) {
			client := tokenClientFor(t, respondToken(t, fakeJWT(t, access)))

			_, err := client.IssuePushToken(context.Background(), tokenProject, "web")

			require.ErrorIs(t, err, build.ErrPushNotGranted)
		})
	}
}

func TestRegistryTokenClient_failsOnNonOKResponses(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusServiceUnavailable} {
		client := tokenClientFor(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })

		_, err := client.IssuePushToken(context.Background(), tokenProject, "web")

		require.Error(t, err)
		require.NotErrorIs(t, err, build.ErrPushNotGranted)
	}
}

func TestRegistryTokenClient_failsOnMalformedTokens(t *testing.T) {
	for name, token := range map[string]string{"empty": "", "not a jwt": "nope", "bad payload": "a.!!!.c"} {
		t.Run(name, func(t *testing.T) {
			client := tokenClientFor(t, respondToken(t, token))

			_, err := client.IssuePushToken(context.Background(), tokenProject, "web")

			require.Error(t, err)
		})
	}
}

func TestRegistryTokenClient_doesNotLeakTheClientSecretInErrors(t *testing.T) {
	client := tokenClientFor(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })

	_, err := client.IssuePushToken(context.Background(), tokenProject, "web")

	require.Error(t, err)
	require.NotContains(t, err.Error(), "s3cret")
}
