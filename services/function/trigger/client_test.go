package trigger_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	fntrigger "github.com/lon9/minerva/services/function/trigger"
)

func TestNewClientVia_dialsTheGivenAddressButKeepsTheFunctionHost(t *testing.T) {
	// Arrange
	var gotHost, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost, gotPath = r.Host, r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "http://fn-abc.env-1.svc/events", strings.NewReader("{}"))
	require.NoError(t, err)

	// Act
	resp, err := fntrigger.NewClientVia(addr).Do(req)

	// Assert
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	require.Equal(t, "fn-abc.env-1.svc", gotHost)
	require.Equal(t, "/events", gotPath)
}

func TestNewClientVia_doesNotFollowRedirects(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://elsewhere.example/", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "http://fn-abc.env-1.svc/events", nil)
	require.NoError(t, err)

	// Act
	resp, err := fntrigger.NewClientVia(strings.TrimPrefix(srv.URL, "http://")).Do(req)

	// Assert
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	require.Equal(t, http.StatusFound, resp.StatusCode)
}
