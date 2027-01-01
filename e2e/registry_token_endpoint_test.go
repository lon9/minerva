package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/tokenverify"
	"github.com/lon9/minerva/services/build"
	"github.com/lon9/minerva/services/iam/admin"
	iamauthz "github.com/lon9/minerva/services/iam/authz"
	"github.com/lon9/minerva/services/registry"
)

// TestRegistryTokenEndpoint_BuildControllerCredentialsReachRealZot wires the
// registry-admin token endpoint (cmd/registry-admin/main.go) to the real
// Hydra (client_credentials, IAM token hook), the real JWKS verifier, the real
// IAM Authz service over Postgres and a real zot enforcing bearer auth, and
// drives it with build.RegistryTokenClient, the client build-controller uses.
// Each hop was only unit-tested against fakes before this.
func TestRegistryTokenEndpoint_BuildControllerCredentialsReachRealZot(t *testing.T) {
	// Arrange
	ctx := context.Background()
	h := startPlatformStatusHarness(t)

	permRepo := repo.NewPermissionRepository(h.pool)
	roleRepo := repo.NewRoleRepository(h.pool)
	bindings := repo.NewRoleBindingRepository(h.pool)
	catalog := admin.NewCatalogService(permRepo, roleRepo)
	require.NoError(t, catalog.RegisterCatalog(ctx, "registry", registry.PermissionSpecs, registry.PredefinedRoleSpecs))
	publisher, err := catalog.GetRoleByName(ctx, registry.PublisherRoleName)
	require.NoError(t, err)

	accountID, clientID, clientSecret := h.createServiceAccount(t, "build-controller")
	_, err = bindings.Create(ctx, rbac.RoleBinding{
		ProjectID: e2eProjectID,
		Principal: rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: accountID},
		RoleID:    publisher.ID,
	})
	require.NoError(t, err)

	authzSvc := iamauthz.NewService(bindings, repo.NewGroupRepository(h.pool), roleRepo, permRepo,
		iamauthz.WithEffectivePermissionsCache(cache.NewEffectivePermissionsCache(dbtest.NewValkey(t))))
	verifier, err := tokenverify.NewJWKSVerifier(ctx, h.hydra.PublicBaseURL+"/.well-known/jwks.json", h.hydra.Issuer, e2eAudience)
	require.NoError(t, err)

	key, certPEM := zotSigningMaterial(t)
	issuer, err := registry.NewTokenIssuer(registry.TokenIssuerConfig{
		Key: key, Issuer: zotTokenIssuer, Service: zotService, TTL: registry.DefaultTokenTTL,
	})
	require.NoError(t, err)
	zotHost := startZot(t, certPEM)

	tokenServer := httptest.NewServer(registry.NewTokenHandler(registry.TokenHandlerConfig{
		Service:       zotService,
		Realm:         "registry.test",
		Authenticator: registry.NewAuthenticator(verifier, registry.NewHydraExchanger(h.hydra.PublicBaseURL, e2eAudience, nil)),
		Authorizer:    registry.NewAuthorizer(&iamAuthzServiceAdapter{svc: authzSvc}, nil),
		Issuer:        issuer,
	}))
	t.Cleanup(tokenServer.Close)

	tokens := func(secret string) *build.RegistryTokenClient {
		return &build.RegistryTokenClient{
			TokenURL: tokenServer.URL, Service: zotService, ClientID: clientID, ClientSecret: secret,
		}
	}
	const otherProjectID = "22222222-2222-4222-8222-222222222222"

	t.Run("a push token from the real endpoint pushes to zot and a pull token resolves the tag", func(t *testing.T) {
		pushToken, err := tokens(clientSecret).IssuePushToken(ctx, e2eProjectID, "web")
		require.NoError(t, err)
		want := pushEmptyImage(t, zotHost, e2eProjectID+"/web", "v1", pushToken)
		resolver := &build.OwnRegistryDigestResolver{Host: zotHost, PlainHTTP: true, Tokens: tokens(clientSecret)}

		got, err := resolver.ResolveOwnDigest(ctx, e2eProjectID, zotHost+"/"+e2eProjectID+"/web:v1")

		require.NoError(t, err)
		require.Equal(t, zotHost+"/"+e2eProjectID+"/web@"+want, got)
	})

	t.Run("a repository of a project the service account has no binding in is not granted", func(t *testing.T) {
		_, pushErr := tokens(clientSecret).IssuePushToken(ctx, otherProjectID, "web")
		_, pullErr := tokens(clientSecret).IssuePullToken(ctx, otherProjectID, "web")

		require.ErrorIs(t, pushErr, build.ErrPushNotGranted)
		require.ErrorIs(t, pullErr, build.ErrImageNotFound)
	})

	t.Run("a wrong client secret is refused with 401", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, tokenServer.URL+"?service="+zotService, nil)
		require.NoError(t, err)
		req.SetBasicAuth(clientID, "not-the-secret")

		resp, err := http.DefaultClient.Do(req)

		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	})
}
