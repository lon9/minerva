package workloadidentity

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	return p
}

func TestNewInClusterClient_SendsCurrentTokenAsBearer(t *testing.T) {
	// Arrange
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
	}))
	t.Cleanup(srv.Close)
	tokenFile := writeFile(t, "token", "tok-1\n")
	client, err := NewInClusterClient(tokenFile, "", time.Second)
	require.NoError(t, err)

	// Act: the kubelet rotates the file in place, so each request re-reads it.
	do := func() string {
		resp, err := client.Get(srv.URL)
		require.NoError(t, err)
		_ = resp.Body.Close()
		return got
	}
	first := do()
	require.NoError(t, os.WriteFile(tokenFile, []byte("tok-2"), 0o600))
	second := do()

	// Assert
	assert.Equal(t, "Bearer tok-1", first)
	assert.Equal(t, "Bearer tok-2", second)
}

func TestNewInClusterClient_TrustsOnlyGivenCA(t *testing.T) {
	// Arrange
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	tokenFile := writeFile(t, "token", "t")

	trusting, err := NewInClusterClient(tokenFile, writeFile(t, "ca.crt", string(caPEM)), time.Second)
	require.NoError(t, err)
	strict, err := NewInClusterClient(tokenFile, "", time.Second)
	require.NoError(t, err)

	// Act
	okResp, okErr := trusting.Get(srv.URL)
	_, badErr := strict.Get(srv.URL)

	// Assert
	require.NoError(t, okErr)
	_ = okResp.Body.Close()
	assert.Error(t, badErr)
}

func TestNewInClusterClient_UnreadableTokenFailsRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("request must not be sent without a credential")
	}))
	t.Cleanup(srv.Close)
	client, err := NewInClusterClient(filepath.Join(t.TempDir(), "missing"), "", time.Second)
	require.NoError(t, err)

	_, err = client.Get(srv.URL)

	assert.Error(t, err)
}

func TestNewInClusterClient_DoesNotForwardTokenOnRedirect(t *testing.T) {
	// Arrange
	var leaked string
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("Authorization")
	}))
	t.Cleanup(other.Close)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusFound)
	}))
	t.Cleanup(origin.Close)
	client, err := NewInClusterClient(writeFile(t, "token", "secret"), "", time.Second)
	require.NoError(t, err)

	// Act
	resp, err := client.Get(origin.URL)
	if err == nil {
		_ = resp.Body.Close()
	}

	// Assert
	assert.Empty(t, leaked)
}

func TestNewInClusterClient_InvalidCAFileIsRejected(t *testing.T) {
	_, err := NewInClusterClient(writeFile(t, "token", "t"), writeFile(t, "ca.crt", "not pem"), time.Second)
	assert.Error(t, err)
}
