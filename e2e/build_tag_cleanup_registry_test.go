package e2e

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	registryv1 "github.com/lon9/minerva/proto/paas/registry/v1"
	"github.com/lon9/minerva/proto/paas/registry/v1/registryv1connect"
	"github.com/lon9/minerva/services/build"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/registry"
)

// asServiceAccount stamps the headers Traefik's ForwardAuth would set for
// build-controller's ServiceAccount onto every gRPC call.
func asServiceAccount(id string) grpc.DialOption {
	return grpc.WithUnaryInterceptor(func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		ctx = metadata.AppendToOutgoingContext(ctx,
			forwardauth.HeaderPrincipalID, id,
			forwardauth.HeaderPrincipalType, "service_account")
		return invoker(ctx, method, req, reply, cc, opts...)
	})
}

func manifestStatus(t *testing.T, host, repository, tag, token string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodHead, fmt.Sprintf("http://%s/v2/%s/manifests/%s", host, repository, tag), nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", ociManifest)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	return resp.StatusCode
}

// TestBuildTagCleanupDeletesThePushedTagThroughRealRegistryAdminAndZot runs the
// build finalizer's TagDeleter over the whole path it takes in production:
// gRPC -> registry-admin's RepositoryServer (authorizing against the caller's
// ForwardAuth headers) -> ZotClient (signing its own scoped token) -> a real zot
// enforcing bearer auth. Unit tests fake each hop; a mismatch in the token's
// delete scope, the tag grammar or the gRPC/Connect framing shows up only here.
func TestBuildTagCleanupDeletesThePushedTagThroughRealRegistryAdminAndZot(t *testing.T) {
	// Arrange
	key, certPEM := zotSigningMaterial(t)
	issuer, err := registry.NewTokenIssuer(registry.TokenIssuerConfig{
		Key: key, Issuer: zotTokenIssuer, Service: zotService, TTL: registry.DefaultTokenTTL,
	})
	require.NoError(t, err)
	host := startZot(t, certPEM)
	zot, err := registry.NewZotClient("http://"+host, issuer, nil)
	require.NoError(t, err)

	const projectID = "11111111-1111-4111-8111-111111111111"
	const repository = "web"
	const pushedTag = "build-bld-0123456789abcdef"
	const otherTag = "release-1"
	name := projectID + "/" + repository
	pusher, err := issuer.Issue("build-controller", []registry.Access{{Type: "repository", Name: name, Actions: []string{"pull", "push"}}})
	require.NoError(t, err)
	pushEmptyImage(t, host, name, pushedTag, pusher.Token)
	pushEmptyImage(t, host, name, otherTag, pusher.Token)

	mux := http.NewServeMux()
	path, handler := serveHandler(registryv1connect.RegisterRegistryServiceHandler, registry.NewRepositoryServer(zot, alwaysAllowChecker{}))
	mux.Handle(path, handler)
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.Protocols = h2cProtocols()
	srv.Start()
	t.Cleanup(srv.Close)
	conn, err := grpc.NewClient(srv.Listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()), asServiceAccount("sa-build-controller"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	deleter := build.NewRegistryTagDeleter(registryv1.NewRegistryServiceClient(conn))
	ctx := context.Background()
	reader, err := issuer.Issue("test", []registry.Access{{Type: "repository", Name: name, Actions: []string{"pull"}}})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, manifestStatus(t, host, name, pushedTag, reader.Token), "precondition: the tag exists")

	// Act
	err = deleter.DeleteTag(ctx, projectID, repository, pushedTag)

	// Assert
	require.NoError(t, err)
	require.Equal(t, http.StatusNotFound, manifestStatus(t, host, name, pushedTag, reader.Token), "the pushed tag must be gone")
	require.Equal(t, http.StatusOK, manifestStatus(t, host, name, otherTag, reader.Token), "other tags in the repository must survive")

	t.Run("a repeated delete is a success, as cleanup is retried", func(t *testing.T) {
		require.NoError(t, deleter.DeleteTag(ctx, projectID, repository, pushedTag))
	})

	t.Run("a repository that never existed is a success too", func(t *testing.T) {
		require.NoError(t, deleter.DeleteTag(ctx, projectID, "never-pushed", pushedTag))
	})
}
