package build_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

// fakeResolver records calls and returns a canned result.
type fakeResolver struct {
	calls  []string
	result string
	err    error
}

func (f *fakeResolver) ResolveDigest(_ context.Context, image string) (string, error) {
	f.calls = append(f.calls, image)
	return f.result, f.err
}

func existingImageBuild(image string) *paasv1beta1.Build {
	b := gitBuild("")
	b.Spec.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: image}
	return b
}

func findCondition(b *paasv1beta1.Build, t string) *metav1.Condition {
	return apimeta.FindStatusCondition(b.Status.Conditions, t)
}

func reconcileBuildWith(t *testing.T, c client.Client, resolver build.ImageDigestResolver) error {
	t.Helper()
	r := &build.BuildReconciler{Client: c, Scheme: c.Scheme(), Config: reconcilerConfig(), DigestResolver: resolver}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testBuildName})
	return err
}

func TestBuildReconciler_existingImageTagIsPinnedToDigest(t *testing.T) {
	// Arrange
	c := reconcilerClient(t, existingImageBuild("docker.io/library/nginx:1.27"))
	resolver := &fakeResolver{result: "docker.io/library/nginx@" + digest}

	// Act
	require.NoError(t, reconcileBuildWith(t, c, resolver))

	// Assert
	got := getBuild(t, c)
	require.Equal(t, paasv1beta1.BuildPhaseSucceeded, got.Status.Phase)
	require.Equal(t, "docker.io/library/nginx@"+digest, got.Status.ImageRef)
	require.Equal(t, []string{"docker.io/library/nginx:1.27"}, resolver.calls)
}

func TestBuildReconciler_existingImageNotFoundFailsTheBuild(t *testing.T) {
	c := reconcilerClient(t, existingImageBuild("docker.io/library/nginx:nope"))
	resolver := &fakeResolver{err: build.ErrImageNotFound}

	require.NoError(t, reconcileBuildWith(t, c, resolver))

	got := getBuild(t, c)
	require.Equal(t, paasv1beta1.BuildPhaseFailed, got.Status.Phase)
	require.Empty(t, got.Status.ImageRef)
	cond := findCondition(got, paasv1beta1.ConditionBuildSucceeded)
	require.NotNil(t, cond)
	require.Equal(t, "ImageNotFound", cond.Reason)
}

func TestBuildReconciler_existingImageRegistryNotAllowedFailsTheBuild(t *testing.T) {
	c := reconcilerClient(t, existingImageBuild("quay.io/acme/app:1"))
	resolver := &fakeResolver{err: build.ErrImageRegistryNotAllowed}

	require.NoError(t, reconcileBuildWith(t, c, resolver))

	got := getBuild(t, c)
	require.Equal(t, paasv1beta1.BuildPhaseFailed, got.Status.Phase)
	require.Equal(t, "ImageRegistryNotAllowed", findCondition(got, paasv1beta1.ConditionBuildSucceeded).Reason)
}

func TestBuildReconciler_existingImageTransientFailureRetries(t *testing.T) {
	c := reconcilerClient(t, existingImageBuild("docker.io/library/nginx:1.27"))
	resolver := &fakeResolver{err: errors.New("dial tcp: i/o timeout")}

	err := reconcileBuildWith(t, c, resolver)

	require.Error(t, err)
	require.Empty(t, getBuild(t, c).Status.Phase, "a transient failure must not finish the Build")
}

// registryServer is a TLS registry stub; handler sees every request.
func registryServer(t *testing.T, h http.HandlerFunc) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	return srv, strings.TrimPrefix(srv.URL, "https://")
}

func newHTTPResolver(srv *httptest.Server, host string) *build.RegistryDigestResolver {
	return &build.RegistryDigestResolver{
		Allowed:   map[string]struct{}{host: {}},
		Transport: srv.Client().Transport,
	}
}

func TestRegistryDigestResolver_resolvesTagFromManifestHead(t *testing.T) {
	srv, host := registryServer(t, func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodHead, r.Method)
		require.Equal(t, "/v2/lib/app/manifests/1", r.URL.Path)
		require.Contains(t, r.Header.Get("Accept"), "application/vnd.oci.image.index.v1+json")
		w.Header().Set("Docker-Content-Digest", digest)
	})

	got, err := newHTTPResolver(srv, host).ResolveDigest(context.Background(), host+"/lib/app:1")

	require.NoError(t, err)
	require.Equal(t, host+"/lib/app@"+digest, got)
}

func TestRegistryDigestResolver_followsAnonymousBearerChallenge(t *testing.T) {
	var host string
	srv, h := registryServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			require.Equal(t, "repository:lib/app:pull", r.URL.Query().Get("scope"))
			require.Empty(t, r.Header.Get("Authorization"), "the token request must be anonymous")
			_, _ = w.Write([]byte(`{"token":"t0k"}`))
		default:
			if r.Header.Get("Authorization") != "Bearer t0k" {
				w.Header().Set("WWW-Authenticate", `Bearer realm="https://`+host+`/token",service="reg",scope="repository:lib/app:pull"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Docker-Content-Digest", digest)
		}
	})
	host = h

	got, err := newHTTPResolver(srv, host).ResolveDigest(context.Background(), host+"/lib/app:1")

	require.NoError(t, err)
	require.Equal(t, host+"/lib/app@"+digest, got)
}

func TestRegistryDigestResolver_forbiddenIsTransientNotNotFound(t *testing.T) {
	srv, host := registryServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })

	_, err := newHTTPResolver(srv, host).ResolveDigest(context.Background(), host+"/lib/app:1")

	require.Error(t, err)
	require.NotErrorIs(t, err, build.ErrImageNotFound)
}

func TestRegistryDigestResolver_rejectsRegistryOutsideAllowList(t *testing.T) {
	var hits atomic.Int32
	srv, host := registryServer(t, func(http.ResponseWriter, *http.Request) { hits.Add(1) })
	r := &build.RegistryDigestResolver{Allowed: map[string]struct{}{"docker.io": {}}, Transport: srv.Client().Transport}

	_, err := r.ResolveDigest(context.Background(), host+"/lib/app:1")

	require.ErrorIs(t, err, build.ErrImageRegistryNotAllowed)
	require.Zero(t, hits.Load(), "a disallowed registry must never be contacted")
}

func TestRegistryDigestResolver_notFound(t *testing.T) {
	srv, host := registryServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })

	_, err := newHTTPResolver(srv, host).ResolveDigest(context.Background(), host+"/lib/app:gone")

	require.ErrorIs(t, err, build.ErrImageNotFound)
}

func TestRegistryDigestResolver_doesNotFollowRedirects(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		elsewhere.Add(1)
		w.Header().Set("Docker-Content-Digest", digest)
	}))
	t.Cleanup(other.Close)
	srv, host := registryServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	})

	_, err := newHTTPResolver(srv, host).ResolveDigest(context.Background(), host+"/lib/app:1")

	require.Error(t, err)
	require.NotErrorIs(t, err, build.ErrImageNotFound)
	require.Zero(t, elsewhere.Load())
}

func TestRegistryDigestResolver_rejectsMalformedDigestHeader(t *testing.T) {
	srv, host := registryServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Docker-Content-Digest", "sha256:short")
	})

	_, err := newHTTPResolver(srv, host).ResolveDigest(context.Background(), host+"/lib/app:1")

	require.Error(t, err)
}

func TestRegistryDigestResolver_digestReferenceNeedsNoRequest(t *testing.T) {
	var hits atomic.Int32
	srv, host := registryServer(t, func(http.ResponseWriter, *http.Request) { hits.Add(1) })

	got, err := newHTTPResolver(srv, host).ResolveDigest(context.Background(), host+"/lib/app@"+digest)

	require.NoError(t, err)
	require.Equal(t, host+"/lib/app@"+digest, got)
	require.Zero(t, hits.Load())
}

func TestRegistryDigestResolver_dockerHubUsesCanonicalEndpoint(t *testing.T) {
	require.Equal(t, "registry-1.docker.io", build.RegistryEndpointHost("docker.io"))
	require.Equal(t, "ghcr.io", build.RegistryEndpointHost("ghcr.io"))
}

func TestBuildReconciler_existingImageOnOwnRegistryIsRecordedAsGiven(t *testing.T) {
	c := reconcilerClient(t, existingImageBuild("registry.example.test/"+testProject+"/web:v1"))
	resolver := &fakeResolver{err: errors.New("must not be called")}

	require.NoError(t, reconcileBuildWith(t, c, resolver))

	require.Empty(t, resolver.calls)
	require.Equal(t, "registry.example.test/"+testProject+"/web:v1", getBuild(t, c).Status.ImageRef)
}

func TestGuardedTransport_refusesNonPublicAddresses(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	client := &http.Client{Transport: build.NewGuardedTransport()}

	_, err := client.Get(srv.URL) // 127.0.0.1

	require.ErrorContains(t, err, "non-public address")
}

// fakeOwnResolver records calls and returns a canned result.
type fakeOwnResolver struct {
	calls  []pushTokenCall
	result string
	err    error
}

func (f *fakeOwnResolver) ResolveOwnDigest(_ context.Context, projectID, image string) (string, error) {
	f.calls = append(f.calls, pushTokenCall{projectID: projectID, repository: image})
	return f.result, f.err
}

func reconcileBuildWithOwn(t *testing.T, c client.Client, own build.OwnImageDigestResolver) error {
	t.Helper()
	r := &build.BuildReconciler{Client: c, Scheme: c.Scheme(), Config: reconcilerConfig(), OwnDigestResolver: own}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testBuildName})
	return err
}

func TestBuildReconciler_existingImageOnOwnRegistryIsPinnedWithTheBuildsProject(t *testing.T) {
	image := "registry.example.test/" + testProject + "/web:v1"
	c := reconcilerClient(t, existingImageBuild(image))
	own := &fakeOwnResolver{result: "registry.example.test/" + testProject + "/web@" + digest}

	require.NoError(t, reconcileBuildWithOwn(t, c, own))

	require.Equal(t, []pushTokenCall{{projectID: testProject, repository: image}}, own.calls)
	require.Equal(t, "registry.example.test/"+testProject+"/web@"+digest, getBuild(t, c).Status.ImageRef)
}

func TestBuildReconciler_existingImageOnOwnRegistryNotFoundFailsTheBuild(t *testing.T) {
	c := reconcilerClient(t, existingImageBuild("registry.example.test/"+testProject+"/web:v1"))

	require.NoError(t, reconcileBuildWithOwn(t, c, &fakeOwnResolver{err: build.ErrImageNotFound}))

	got := getBuild(t, c)
	require.Equal(t, paasv1beta1.BuildPhaseFailed, got.Status.Phase)
	require.Equal(t, "ImageNotFound", findCondition(got, paasv1beta1.ConditionBuildSucceeded).Reason)
}

func TestBuildReconciler_existingImageOnOwnRegistryFromAnotherProjectByTagFailsWithoutResolving(t *testing.T) {
	// The Service rejects this at CreateBuild; the controller repeats the check
	// so a Build created by another path cannot make the controller resolve a
	// tag in a repository its Build's project has no binding for.
	for _, own := range []build.OwnImageDigestResolver{nil, &fakeOwnResolver{err: errors.New("must not be called")}} {
		c := reconcilerClient(t, existingImageBuild("registry.example.test/other-project/web:v1"))

		require.NoError(t, reconcileBuildWithOwn(t, c, own))

		got := getBuild(t, c)
		require.Equal(t, paasv1beta1.BuildPhaseFailed, got.Status.Phase)
		require.Equal(t, "SharedImageNotPinned", findCondition(got, paasv1beta1.ConditionBuildSucceeded).Reason)
		require.Empty(t, got.Status.ImageRef)
	}
}

func TestBuildReconciler_existingImageOnOwnRegistryFromAnotherProjectByDigestIsRecordedAsGiven(t *testing.T) {
	// Sharing is decided when the Build is created and again by the registry when
	// the image is pulled; the controller has nothing to resolve.
	ref := "registry.example.test/other-project/web@" + digest
	c := reconcilerClient(t, existingImageBuild(ref))

	require.NoError(t, reconcileBuildWithOwn(t, c, &fakeOwnResolver{err: errors.New("must not be called")}))

	got := getBuild(t, c)
	require.Equal(t, paasv1beta1.BuildPhaseSucceeded, got.Status.Phase)
	require.Equal(t, ref, got.Status.ImageRef)
}

func TestRegistryDigestResolver_rejectionNamesTheAllowedRegistries(t *testing.T) {
	r := &build.RegistryDigestResolver{Allowed: map[string]struct{}{"ghcr.io": {}, "docker.io": {}}}

	_, err := r.ResolveDigest(context.Background(), "quay.io/lib/app:1")

	require.ErrorIs(t, err, build.ErrImageRegistryNotAllowed)
	require.ErrorContains(t, err, "allowed: docker.io, ghcr.io")
}
