package main

import (
	"context"
	"crypto/tls"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/clusterprobe"
)

func checkTLS(t *testing.T, platformCA, address string, roots clusterprobe.Roots) clusterprobe.Result {
	t.Helper()
	// A failing open probe is retried; one attempt is enough here.
	before := probeAttempts
	probeAttempts = 1
	t.Cleanup(func() { probeAttempts = before })
	probes, err := clusterprobe.EncodeProbes([]clusterprobe.Probe{{Name: "entrance", Type: clusterprobe.TypeTLS,
		Address: address, Roots: roots, Expect: clusterprobe.ExpectOpen}})
	require.NoError(t, err)
	file := filepath.Join(t.TempDir(), "result")
	env := map[string]string{clusterprobe.EnvProbes: probes, clusterprobe.EnvPlatformCA: platformCA}

	require.NoError(t, run(context.Background(), []string{"check", "--result-file", file},
		func(k string) string { return env[k] }, io.Discard))

	message, err := os.ReadFile(file)
	require.NoError(t, err)
	results, err := clusterprobe.DecodeResults(string(message))
	require.NoError(t, err)
	require.Len(t, results, 1)
	return results[0]
}

// tlsServer is a server with httptest's certificate, valid for 127.0.0.1 and
// not for localhost, and the PEM that verifies it.
func tlsServer(t *testing.T, config *tls.Config) (address, ca string) {
	t.Helper()
	server := httptest.NewUnstartedServer(http.NotFoundHandler())
	server.TLS = config
	server.StartTLS()
	t.Cleanup(server.Close)
	return server.Listener.Addr().String(),
		string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
}

func TestCheckVerifiesAServerAgainstThePlatformCA(t *testing.T) {
	address, ca := tlsServer(t, nil)

	result := checkTLS(t, ca, address, clusterprobe.RootsPlatform)

	assert.True(t, result.Pass, result.Got)
}

func TestCheckRefusesACertificateItsRootsDoNotCover(t *testing.T) {
	address, ca := tlsServer(t, nil)
	_, port, err := net.SplitHostPort(address)
	require.NoError(t, err)
	for name, tc := range map[string]struct {
		ca, address, want string
		roots             clusterprobe.Roots
	}{
		"not publicly certified": {ca: ca, address: address, roots: clusterprobe.RootsSystem, want: "x509"},
		"another name":           {ca: ca, address: "localhost:" + port, roots: clusterprobe.RootsPlatform, want: "x509"},
		"no Platform CA":         {address: address, roots: clusterprobe.RootsPlatform, want: clusterprobe.EnvPlatformCA},
	} {
		t.Run(name, func(t *testing.T) {
			result := checkTLS(t, tc.ca, tc.address, tc.roots)

			assert.False(t, result.Pass)
			assert.Contains(t, result.Got, tc.want)
		})
	}
}

// iam-authz. and otlp. require a client certificate under TLS 1.3, which the
// probe has none of: the server says so only after the client has verified it.
func TestCheckVerifiesAServerThatRequiresAClientCertificate(t *testing.T) {
	address, ca := tlsServer(t, &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert})

	result := checkTLS(t, ca, address, clusterprobe.RootsPlatform)

	assert.True(t, result.Pass, result.Got)
}
