package invoker

import (
	"context"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestConfigFromEnv(t *testing.T) {
	valid := map[string]string{
		EnvURL:            "http://fn-aaaaaaaaaa.env-e1.svc/tick",
		EnvMethod:         "POST",
		EnvHeaders:        `{"X-Trace":"1"}`,
		EnvBody:           `{"a":1}`,
		EnvTimeoutSeconds: "30",
	}
	with := func(k, v string) map[string]string {
		out := map[string]string{}
		maps.Copy(out, valid)
		out[k] = v
		return out
	}
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{name: "valid", env: valid},
		{name: "headers and body are optional", env: map[string]string{EnvURL: valid[EnvURL], EnvMethod: "GET", EnvTimeoutSeconds: "5"}},
		{name: "missing url", env: with(EnvURL, ""), wantErr: EnvURL},
		{name: "non-http url", env: with(EnvURL, "file:///etc/passwd"), wantErr: EnvURL},
		{name: "unknown method", env: with(EnvMethod, "TRACE"), wantErr: EnvMethod},
		{name: "headers not json", env: with(EnvHeaders, "x"), wantErr: EnvHeaders},
		{name: "timeout not a number", env: with(EnvTimeoutSeconds, "soon"), wantErr: EnvTimeoutSeconds},
		{name: "timeout zero", env: with(EnvTimeoutSeconds, "0"), wantErr: EnvTimeoutSeconds},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := ConfigFromEnv(envOf(tc.env))
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.env[EnvURL], cfg.URL)
		})
	}
}

func TestRun_sendsTheConfiguredRequestAndSucceedsOn2xx(t *testing.T) {
	var gotMethod, gotHeader, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotHeader = r.Method, r.Header.Get("X-Trace")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	err := Run(context.Background(), Config{
		URL: srv.URL + "/tick", Method: "POST", Headers: map[string]string{"X-Trace": "1"}, Body: `{"a":1}`, Timeout: time.Second,
	}, srv.Client())

	require.NoError(t, err)
	require.Equal(t, "POST", gotMethod)
	require.Equal(t, "1", gotHeader)
	require.Equal(t, `{"a":1}`, gotBody)
}

func TestRun_failsOnNon2xxIncludingRedirects(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusBadRequest, http.StatusInternalServerError, http.StatusServiceUnavailable} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if status == http.StatusFound {
				w.Header().Set("Location", "/elsewhere")
			}
			w.WriteHeader(status)
		}))

		err := Run(context.Background(), Config{URL: srv.URL, Method: "GET", Timeout: time.Second}, nil)

		srv.Close()
		require.Error(t, err, "status %d", status)
		require.ErrorContains(t, err, http.StatusText(status))
	}
}

func TestRun_failsWhenTheFunctionOutlastsTheTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer srv.Close()

	err := Run(context.Background(), Config{URL: srv.URL, Method: "GET", Timeout: 50 * time.Millisecond}, nil)

	require.Error(t, err)
}
