package e2e

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/lon9/minerva/services/build"
	"github.com/lon9/minerva/services/registry"
)

const (
	// zotImage matches deploy/helm/zot.
	zotImage       = "ghcr.io/project-zot/zot:v2.1.24"
	zotTokenIssuer = "registry-admin"
	zotService     = "registry.test"
	ociEmptyConfig = "application/vnd.oci.empty.v1+json"
	ociManifest    = "application/vnd.oci.image.manifest.v1+json"
)

// zotConfig mirrors deploy/helm/zot's http.auth.bearer block, with local
// storage instead of S3.
const zotConfig = `{
  "distSpecVersion": "1.1.0",
  "storage": {"rootDirectory": "/tmp/zot"},
  "http": {
    "address": "0.0.0.0",
    "port": "5000",
    "compat": ["docker2s2"],
    "auth": {"bearer": {"realm": "https://registry.test/token", "service": "registry.test", "cert": "/etc/zot/token.crt"}}
  },
  "log": {"level": "info"}
}`

// pullTokenIssuer signs pull tokens with the real registry.TokenIssuer, the way
// registry-admin's /token endpoint does after IAM allowed the pull.
type pullTokenIssuer struct {
	issuer *registry.TokenIssuer
	// granted is the access the fake authorizer lets through; a repository not
	// in it gets a token with no actions, as registry-admin answers a refusal.
	granted map[string]bool
}

func (p *pullTokenIssuer) IssuePullToken(_ context.Context, projectID, repository string) (string, error) {
	name := projectID + "/" + repository
	actions := []string{}
	if p.granted[name] {
		actions = []string{"pull"}
	}
	t, err := p.issuer.Issue("build-controller", []registry.Access{{Type: "repository", Name: name, Actions: actions}})
	if err != nil {
		return "", err
	}
	return t.Token, nil
}

func zotSigningMaterial(t *testing.T) (*ecdsa.PrivateKey, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: zotTokenIssuer},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	return key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func startZot(t *testing.T, certPEM []byte) string {
	t.Helper()
	ctx := context.Background()
	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		Image:        zotImage,
		ExposedPorts: []string{"5000/tcp"},
		Files: []testcontainers.ContainerFile{
			{Reader: strings.NewReader(zotConfig), ContainerFilePath: "/etc/zot/config.json", FileMode: 0o644},
			{Reader: bytes.NewReader(certPEM), ContainerFilePath: "/etc/zot/token.crt", FileMode: 0o644},
		},
		Cmd: []string{"serve", "/etc/zot/config.json"},
		// A bare port check passes on Docker's proxy before zot is up; wait for
		// the bearer challenge zot answers /v2/ with.
		WaitingFor: wait.ForHTTP("/v2/").WithPort("5000/tcp").
			WithStatusCodeMatcher(func(status int) bool { return status == http.StatusUnauthorized }).
			WithStartupTimeout(2 * time.Minute),
		Started: true,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = testcontainers.TerminateContainer(c) })
	host, err := c.PortEndpoint(ctx, "5000/tcp", "")
	require.NoError(t, err)
	return host
}

func sha256Digest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// pushEmptyImage pushes a minimal OCI image (empty config, no layers) as
// repository:tag using a token that grants pull and push, and returns its digest.
func pushEmptyImage(t *testing.T, host, repository, tag, token string) string {
	t.Helper()
	config := []byte("{}")
	configDigest := sha256Digest(config)
	do := func(method, url, contentType string, body []byte) *http.Response {
		req, err := http.NewRequest(method, url, bytes.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+token)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		t.Cleanup(func() { _ = resp.Body.Close() })
		return resp
	}

	start := do(http.MethodPost, fmt.Sprintf("http://%s/v2/%s/blobs/uploads/", host, repository), "", nil)
	require.Equal(t, http.StatusAccepted, start.StatusCode)
	loc := start.Header.Get("Location")
	if !strings.HasPrefix(loc, "http") {
		loc = "http://" + host + loc
	}
	sep := "?"
	if strings.Contains(loc, "?") {
		sep = "&"
	}
	put := do(http.MethodPut, loc+sep+"digest="+configDigest, "application/octet-stream", config)
	require.Equal(t, http.StatusCreated, put.StatusCode)

	manifest := []byte(fmt.Sprintf(
		`{"schemaVersion":2,"mediaType":%q,"config":{"mediaType":%q,"digest":%q,"size":%d},"layers":[]}`,
		ociManifest, ociEmptyConfig, configDigest, len(config)))
	m := do(http.MethodPut, fmt.Sprintf("http://%s/v2/%s/manifests/%s", host, repository, tag), ociManifest, manifest)
	require.Equal(t, http.StatusCreated, m.StatusCode)
	return sha256Digest(manifest)
}

// TestOwnRegistryDigestResolvesAgainstRealZot checks the ADR-0088 existing_image
// path against a real zot enforcing bearer auth: the pull token the resolver
// presents is the one registry.TokenIssuer signs, so a mismatch in issuer,
// audience, access claim shape or ES256 key would show up here and not in the
// resolver's httptest unit tests.
func TestOwnRegistryDigestResolvesAgainstRealZot(t *testing.T) {
	// Arrange
	key, certPEM := zotSigningMaterial(t)
	issuer, err := registry.NewTokenIssuer(registry.TokenIssuerConfig{
		Key: key, Issuer: zotTokenIssuer, Service: zotService, TTL: registry.DefaultTokenTTL,
	})
	require.NoError(t, err)
	host := startZot(t, certPEM)

	const projectID = "11111111-1111-4111-8111-111111111111"
	const otherProjectID = "22222222-2222-4222-8222-222222222222"
	pusher, err := issuer.Issue("build-controller", []registry.Access{
		{Type: "repository", Name: projectID + "/web", Actions: []string{"pull", "push"}},
		{Type: "repository", Name: otherProjectID + "/web", Actions: []string{"pull", "push"}},
	})
	require.NoError(t, err)
	want := pushEmptyImage(t, host, projectID+"/web", "v1", pusher.Token)
	pushEmptyImage(t, host, otherProjectID+"/web", "v1", pusher.Token)

	resolver := &build.OwnRegistryDigestResolver{
		Host:      host,
		PlainHTTP: true,
		Tokens: &pullTokenIssuer{issuer: issuer, granted: map[string]bool{
			projectID + "/web": true,
		}},
	}
	ctx := context.Background()

	t.Run("pins a tag in the project's own repository to its digest", func(t *testing.T) {
		got, err := resolver.ResolveOwnDigest(ctx, projectID, host+"/"+projectID+"/web:v1")

		require.NoError(t, err)
		require.Equal(t, host+"/"+projectID+"/web@"+want, got)
	})

	t.Run("reports a missing tag as not found", func(t *testing.T) {
		_, err := resolver.ResolveOwnDigest(ctx, projectID, host+"/"+projectID+"/web:missing")

		require.ErrorIs(t, err, build.ErrImageNotFound)
	})

	t.Run("refuses another project's repository before contacting the registry", func(t *testing.T) {
		_, err := resolver.ResolveOwnDigest(ctx, projectID, host+"/"+otherProjectID+"/web:v1")

		require.Error(t, err)
		require.NotErrorIs(t, err, build.ErrImageNotFound)
	})

	t.Run("reports a repository the token grants nothing on as not found", func(t *testing.T) {
		denied := *resolver
		denied.Tokens = &pullTokenIssuer{issuer: issuer, granted: map[string]bool{}}

		_, err := denied.ResolveOwnDigest(ctx, projectID, host+"/"+projectID+"/web:v1")

		require.ErrorIs(t, err, build.ErrImageNotFound)
	})
}
