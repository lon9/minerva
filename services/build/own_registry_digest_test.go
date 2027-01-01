package build_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/build"
)

// fakePullTokens records the repositories a pull token was requested for.
type fakePullTokens struct {
	calls []pushTokenCall
	token string
	err   error
}

func (f *fakePullTokens) IssuePullToken(_ context.Context, projectID, repository string) (string, error) {
	f.calls = append(f.calls, pushTokenCall{projectID: projectID, repository: repository})
	return f.token, f.err
}

func newOwnResolver(srv interface{ Client() *http.Client }, host string, tokens build.PullTokenIssuer) *build.OwnRegistryDigestResolver {
	return &build.OwnRegistryDigestResolver{Host: host, Tokens: tokens, Transport: srv.Client().Transport}
}

func tokenWithAccess(t *testing.T, name string, actions ...string) string {
	t.Helper()
	return fakeJWT(t, []map[string]any{{"type": "repository", "name": name, "actions": actions}})
}

func TestOwnRegistryDigestResolver_resolvesWithAPullTokenForTheProjectRepository(t *testing.T) {
	// Arrange
	srv, host := registryServer(t, func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodHead, r.Method)
		require.Equal(t, "/v2/"+testProject+"/web/manifests/v1", r.URL.Path)
		require.Equal(t, "Bearer pull-token", r.Header.Get("Authorization"))
		w.Header().Set("Docker-Content-Digest", digest)
	})
	tokens := &fakePullTokens{token: "pull-token"}

	// Act
	got, err := newOwnResolver(srv, host, tokens).ResolveOwnDigest(context.Background(), testProject, host+"/"+testProject+"/web:v1")

	// Assert
	require.NoError(t, err)
	require.Equal(t, host+"/"+testProject+"/web@"+digest, got)
	require.Equal(t, []pushTokenCall{{projectID: testProject, repository: "web"}}, tokens.calls)
}

func TestOwnRegistryDigestResolver_refusesAnotherProjectsTagWithoutAnyRequest(t *testing.T) {
	srv, host := registryServer(t, func(http.ResponseWriter, *http.Request) { t.Error("registry must not be contacted") })
	tokens := &fakePullTokens{token: "pull-token"}

	_, err := newOwnResolver(srv, host, tokens).ResolveOwnDigest(context.Background(), testProject, host+"/other/web:v1")

	require.ErrorIs(t, err, build.ErrSharedImageNotPinned)
	require.Empty(t, tokens.calls)
}

func TestOwnRegistryDigestResolver_refusesAnotherRegistry(t *testing.T) {
	srv, host := registryServer(t, func(http.ResponseWriter, *http.Request) { t.Error("registry must not be contacted") })

	_, err := newOwnResolver(srv, host, &fakePullTokens{}).ResolveOwnDigest(context.Background(), testProject, "ghcr.io/"+testProject+"/web:v1")

	require.ErrorIs(t, err, build.ErrImageRegistryNotAllowed)
}

func TestOwnRegistryDigestResolver_digestReferenceNeedsNoRequest(t *testing.T) {
	srv, host := registryServer(t, func(http.ResponseWriter, *http.Request) { t.Error("registry must not be contacted") })
	tokens := &fakePullTokens{}

	got, err := newOwnResolver(srv, host, tokens).ResolveOwnDigest(context.Background(), testProject, host+"/"+testProject+"/web@"+digest)

	require.NoError(t, err)
	require.Equal(t, host+"/"+testProject+"/web@"+digest, got)
	require.Empty(t, tokens.calls)
}

func TestOwnRegistryDigestResolver_missingOrUnauthorizedImageIsNotFound(t *testing.T) {
	// A 404 and a denied pull look the same to the caller, so a tenant cannot
	// probe which repositories exist.
	for _, status := range []int{http.StatusNotFound, http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			// Arrange
			srv, host := registryServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })

			// Act
			_, err := newOwnResolver(srv, host, &fakePullTokens{token: "t"}).ResolveOwnDigest(context.Background(), testProject, host+"/"+testProject+"/web:v1")

			// Assert
			require.ErrorIs(t, err, build.ErrImageNotFound)
		})
	}
}

func TestOwnRegistryDigestResolver_registryServerErrorIsTransient(t *testing.T) {
	srv, host := registryServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })

	_, err := newOwnResolver(srv, host, &fakePullTokens{token: "t"}).ResolveOwnDigest(context.Background(), testProject, host+"/"+testProject+"/web:v1")

	require.Error(t, err)
	require.NotErrorIs(t, err, build.ErrImageNotFound)
}

func TestOwnRegistryDigestResolver_tokenFailureIsTransient(t *testing.T) {
	srv, host := registryServer(t, func(http.ResponseWriter, *http.Request) { t.Error("registry must not be contacted") })

	_, err := newOwnResolver(srv, host, &fakePullTokens{err: context.DeadlineExceeded}).ResolveOwnDigest(context.Background(), testProject, host+"/"+testProject+"/web:v1")

	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotErrorIs(t, err, build.ErrImageNotFound)
}

func TestOwnRegistryDigestResolver_doesNotFollowRedirects(t *testing.T) {
	srv, host := registryServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.example.test/x", http.StatusFound)
	})

	_, err := newOwnResolver(srv, host, &fakePullTokens{token: "t"}).ResolveOwnDigest(context.Background(), testProject, host+"/"+testProject+"/web:v1")

	require.Error(t, err)
	require.NotErrorIs(t, err, build.ErrImageNotFound)
}

func TestRegistryTokenClient_IssuePullTokenRequestsPullOnlyAndChecksTheGrant(t *testing.T) {
	var scope string
	srv, host := registryServer(t, func(w http.ResponseWriter, r *http.Request) {
		scope = r.URL.Query().Get("scope")
		_, _ = w.Write([]byte(`{"token":"` + tokenWithAccess(t, testProject+"/web", "pull") + `"}`))
	})
	c := &build.RegistryTokenClient{TokenURL: srv.URL + "/token", Service: host, ClientID: "id", ClientSecret: "s", HTTPClient: srv.Client()}

	token, err := c.IssuePullToken(context.Background(), testProject, "web")

	require.NoError(t, err)
	require.NotEmpty(t, token)
	require.Equal(t, "repository:"+testProject+"/web:pull", scope)
}

func TestRegistryTokenClient_IssuePullTokenWithoutPullGrantIsNotFound(t *testing.T) {
	srv, host := registryServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"token":"` + tokenWithAccess(t, testProject+"/web") + `"}`))
	})
	c := &build.RegistryTokenClient{TokenURL: srv.URL + "/token", Service: host, ClientID: "id", ClientSecret: "s", HTTPClient: srv.Client()}

	_, err := c.IssuePullToken(context.Background(), testProject, "web")

	require.ErrorIs(t, err, build.ErrImageNotFound)
}

func TestOwnRegistryDigestResolver_plainHTTPIsOptIn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Docker-Content-Digest", digest)
	}))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	image := host + "/" + testProject + "/web:v1"
	r := &build.OwnRegistryDigestResolver{Host: host, Tokens: &fakePullTokens{token: "t"}, PlainHTTP: true}

	got, err := r.ResolveOwnDigest(context.Background(), testProject, image)

	require.NoError(t, err)
	require.Equal(t, host+"/"+testProject+"/web@"+digest, got)
	r.PlainHTTP = false
	_, err = r.ResolveOwnDigest(context.Background(), testProject, image)
	require.Error(t, err)
}
