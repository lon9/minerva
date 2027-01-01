package workloadobs

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/kubeclient"
)

// writeKubeconfig points a kubeconfig at server, authenticating with the
// token read from tokenFile, as the admin services' projected tokens are.
func writeKubeconfig(t *testing.T, server *httptest.Server, tokenFile string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kubeconfig")
	content := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: c
  cluster: {server: %s, insecure-skip-tls-verify: true}
users:
- name: u
  user: {tokenFile: %s}
contexts:
- name: ctx
  context: {cluster: c, user: u}
current-context: ctx
`, server.URL, tokenFile)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestRegistryTransport_reachesTheServiceProxyOfTheNamedClusterWithItsCredential(t *testing.T) {
	// Arrange
	var gotAuth, gotPath string
	apiserver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotPath = r.Header.Get("Authorization"), r.URL.Path
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[]}}`))
	}))
	t.Cleanup(apiserver.Close)
	tokenFile := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(tokenFile, []byte("sa-token"), 0o600))
	registry := kubeclient.NewRegistry(map[string]string{"c2": writeKubeconfig(t, apiserver, tokenFile)})
	prom := NewPrometheus(NewRegistryTransport(registry), testMetricsTarget)

	// Act
	_, err := prom.QueryRange(context.Background(), "c2", "up", testNow.Add(-time.Hour), testNow, time.Minute)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "Bearer sa-token", gotAuth)
	require.Equal(t, "/api/v1/namespaces/monitoring/services/prometheus:9090/proxy/api/v1/query_range", gotPath)
}

func TestRegistryTransport_anUnconfiguredClusterIsUnavailable(t *testing.T) {
	// Arrange
	prom := NewPrometheus(NewRegistryTransport(kubeclient.NewRegistry(map[string]string{"c1": "/nonexistent"})), testMetricsTarget)

	// Act
	_, err := prom.QueryRange(context.Background(), "c9", "up", testNow.Add(-time.Hour), testNow, time.Minute)

	// Assert
	require.ErrorIs(t, err, ErrBackendUnavailable)
}

func TestProxyTarget_ValidateRefusesWhatCouldEscapeTheProxyPath(t *testing.T) {
	for name, target := range map[string]ProxyTarget{
		"namespace slash": {Namespace: "a/b", Service: "prometheus", Port: "9090"},
		"service query":   {Namespace: "monitoring", Service: "p?x=1", Port: "9090"},
		"port slash":      {Namespace: "monitoring", Service: "prometheus", Port: "90/90"},
		"empty":           {},
	} {
		t.Run(name, func(t *testing.T) {
			require.Error(t, target.Validate())
		})
	}
	require.NoError(t, testMetricsTarget.Validate())
}

func TestRegistryTransport_holdsRequestsToTheConfiguredClientRate(t *testing.T) {
	// Arrange
	apiserver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[]}}`))
	}))
	t.Cleanup(apiserver.Close)
	tokenFile := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(tokenFile, []byte("sa-token"), 0o600))
	limits := kubeclient.Limits{QPS: 10, Burst: 1, Timeout: 30 * time.Second}
	registry := kubeclient.NewRegistryWithLimits(map[string]string{"c2": writeKubeconfig(t, apiserver, tokenFile)}, limits)
	prom := NewPrometheus(NewRegistryTransport(registry), testMetricsTarget)

	// Act
	start := time.Now()
	for i := 0; i < 5; i++ {
		_, err := prom.QueryRange(context.Background(), "c2", "up", testNow.Add(-time.Hour), testNow, time.Minute)
		require.NoError(t, err)
	}
	elapsed := time.Since(start)

	// Assert: 5 requests at 10 QPS with burst 1 need at least 4 intervals of 100ms.
	require.GreaterOrEqual(t, elapsed, 350*time.Millisecond)
}

func TestRegistryTransport_followsAChangedKubeconfigOfTheCluster(t *testing.T) {
	// Arrange
	hits := map[string]int{}
	newServer := func(name string) *httptest.Server {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits[name]++
			_, _ = w.Write([]byte(`{"status":"success","data":{"result":[]}}`))
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	first, second := newServer("first"), newServer("second")
	tokenFile := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(tokenFile, []byte("sa-token"), 0o600))
	dir := t.TempDir()
	put := func(srv *httptest.Server) {
		body, err := os.ReadFile(writeKubeconfig(t, srv, tokenFile))
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "c2"+kubeclient.KubeconfigSuffix), body, 0o600))
	}
	put(first)
	registry, err := kubeclient.NewRegistryFromEnv(func(k string) string {
		if k == kubeclient.ClustersDirEnvVar {
			return dir
		}
		return ""
	})
	require.NoError(t, err)
	prom := NewPrometheus(NewRegistryTransport(registry), testMetricsTarget)
	query := func() {
		_, err := prom.QueryRange(context.Background(), "c2", "up", testNow.Add(-time.Hour), testNow, time.Minute)
		require.NoError(t, err)
	}
	query()

	// Act
	put(second)
	require.NoError(t, registry.Refresh())
	query()

	// Assert
	require.Equal(t, map[string]int{"first": 1, "second": 1}, hits)
}
