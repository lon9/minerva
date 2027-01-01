package application

import (
	"context"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

const (
	proxyHost  = "my-app.localhost:8787"
	proxyToken = "platform-token"
)

func staticToken(context.Context) (string, error) { return proxyToken, nil }

// proxyTo builds the proxy in front of an app served by handler.
func proxyTo(t *testing.T, token tokenFunc, handler http.HandlerFunc) http.Handler {
	t.Helper()
	app := httptest.NewTLSServer(handler)
	t.Cleanup(app.Close)
	target, err := url.Parse(app.URL)
	if err != nil {
		t.Fatal(err)
	}
	return newProxyHandler(target, proxyHosts("my-app.apps.example.com", 8787), token, app.Client().Transport)
}

func through(h http.Handler, method, host string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://"+host+"/path?q=1", nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestProxyAddsTheTokenInItsOwnHeader(t *testing.T) {
	var got http.Header
	var path string
	h := proxyTo(t, staticToken, func(w http.ResponseWriter, r *http.Request) { got, path = r.Header, r.URL.String() })

	rec := through(h, http.MethodGet, proxyHost, map[string]string{"X-Minerva-Authorization": "Bearer spoofed", "Authorization": "Basic app"})

	if rec.Code != http.StatusOK || path != "/path?q=1" {
		t.Fatalf("code=%d path=%q", rec.Code, path)
	}
	if got.Get("X-Minerva-Authorization") != "Bearer "+proxyToken || got.Get("Authorization") != "Basic app" {
		t.Fatalf("headers = %v", got)
	}
}

// A web page open in the same browser must not be able to use the proxy: by DNS rebinding (foreign
// Host), by a cross-origin request (Origin) or by a cross-site one (Sec-Fetch-Site).
func TestProxyRefusesRequestsFromOtherSites(t *testing.T) {
	cases := []struct {
		name, host string
		headers    map[string]string
		want       int
	}{
		{"own name", proxyHost, nil, http.StatusOK},
		{"localhost", "localhost:8787", nil, http.StatusOK},
		{"loopback address", "127.0.0.1:8787", nil, http.StatusOK},
		{"typed URL", proxyHost, map[string]string{"Sec-Fetch-Site": "none"}, http.StatusOK},
		{"same origin", proxyHost, map[string]string{"Origin": "http://" + proxyHost, "Sec-Fetch-Site": "same-origin"}, http.StatusOK},
		{"rebound name", "evil.example:8787", nil, http.StatusForbidden},
		{"another port", "localhost:9999", nil, http.StatusForbidden},
		{"foreign origin", proxyHost, map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"another local server", proxyHost, map[string]string{"Origin": "http://localhost:3000"}, http.StatusForbidden},
		{"null origin", proxyHost, map[string]string{"Origin": "null"}, http.StatusForbidden},
		{"cross-site", proxyHost, map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"same-site", proxyHost, map[string]string{"Sec-Fetch-Site": "same-site"}, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reached := false
			h := proxyTo(t, staticToken, func(http.ResponseWriter, *http.Request) { reached = true })

			rec := through(h, http.MethodPost, tc.host, tc.headers)

			if rec.Code != tc.want || reached != (tc.want == http.StatusOK) {
				t.Fatalf("code=%d reached=%v", rec.Code, reached)
			}
		})
	}
}

func TestProxyMapsTheAppsOriginToItsOwn(t *testing.T) {
	var origin, appHost string
	h := proxyTo(t, staticToken, func(w http.ResponseWriter, r *http.Request) {
		origin, appHost = r.Header.Get("Origin"), r.Host
		w.Header().Add("Set-Cookie", "a=1; Path=/; Domain=my-app.apps.example.com; HttpOnly")
		w.Header().Set("Location", "https://"+r.Host+"/next?x=1")
		w.WriteHeader(http.StatusFound)
	})

	rec := through(h, http.MethodPost, proxyHost, map[string]string{"Origin": "http://" + proxyHost})

	if origin != "https://"+appHost {
		t.Errorf("origin = %q, app host = %q", origin, appHost)
	}
	if got := rec.Header().Get("Location"); got != "http://"+proxyHost+"/next?x=1" {
		t.Errorf("location = %q", got)
	}
	if got := rec.Header().Get("Set-Cookie"); got != "a=1; Path=/; HttpOnly" {
		t.Errorf("cookie = %q", got)
	}
}

func TestProxyLeavesOtherRedirectsAlone(t *testing.T) {
	h := proxyTo(t, staticToken, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://idp.example/login", http.StatusFound)
	})

	rec := through(h, http.MethodGet, proxyHost, nil)

	if got := rec.Header().Get("Location"); got != "https://idp.example/login" {
		t.Fatalf("location = %q", got)
	}
}

func TestProxyForwardsNothingWithoutAToken(t *testing.T) {
	reached := false
	h := proxyTo(t, func(context.Context) (string, error) { return "", errors.New("not logged in") },
		func(http.ResponseWriter, *http.Request) { reached = true })

	rec := through(h, http.MethodGet, proxyHost, nil)

	if rec.Code != http.StatusBadGateway || reached {
		t.Fatalf("code=%d reached=%v", rec.Code, reached)
	}
}

func TestProxyTransportDialsTheGivenAddressAndTrustsTheGivenCA(t *testing.T) {
	app := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, r.Host) }))
	defer app.Close()
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: app.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	// httptest's certificate is for example.com, which the transport never resolves.
	transport, err := proxyTransport(app.Listener.Addr().String(), caFile)
	if err != nil {
		t.Fatal(err)
	}

	resp, err := (&http.Client{Transport: transport}).Get("https://example.com/")

	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if body, _ := io.ReadAll(resp.Body); string(body) != "example.com" {
		t.Fatalf("body = %q", body)
	}
}

func TestProxyTransportRejectsAnUnreadableCA(t *testing.T) {
	notPEM := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(notPEM, []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{notPEM, filepath.Join(t.TempDir(), "missing")} {
		if _, err := proxyTransport("", file); err == nil {
			t.Errorf("%s: no error", file)
		}
	}
}
