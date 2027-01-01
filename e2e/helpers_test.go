package e2e

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func jsonBody(b []byte) io.Reader { return bytes.NewReader(b) }

// waitForHTTP polls target until it responds (any status) or fails the
// test, so callers don't race a just-started http.Server's own goroutine.
func waitForHTTP(t *testing.T, target string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get(target)
		if err == nil {
			resp.Body.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("wait for %s: %v", target, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// redirectLocation GETs target and returns the Location header of the
// redirect response it expects back, failing the test (with the response
// body for diagnostics) if the response isn't a redirect.
func redirectLocation(t *testing.T, client *http.Client, target, step string) string {
	t.Helper()
	resp, err := client.Get(target)
	if err != nil {
		t.Fatalf("%s: request %s: %v", step, target, err)
	}
	defer resp.Body.Close()

	loc := resp.Header.Get("Location")
	if resp.StatusCode < 300 || resp.StatusCode >= 400 || loc == "" {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("%s: got status %d (want a redirect) for %s, body: %s", step, resp.StatusCode, target, body)
	}
	return loc
}

// postFormRedirectLocation POSTs form to target and returns the Location
// header of the redirect response it expects back, failing the test (with
// the response body for diagnostics) if the response isn't a redirect. The
// POST counterpart of redirectLocation, for endpoints (like
// the device pages' forms) whose side effect happens
// on the POST itself rather than a followed-up GET.
func postFormRedirectLocation(t *testing.T, client *http.Client, target string, form url.Values, step string) string {
	t.Helper()
	resp, err := client.PostForm(target, form)
	if err != nil {
		t.Fatalf("%s: POST %s: %v", step, target, err)
	}
	defer resp.Body.Close()

	loc := resp.Header.Get("Location")
	if resp.StatusCode < 300 || resp.StatusCode >= 400 || loc == "" {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("%s: got status %d (want a redirect) for POST %s, body: %s", step, resp.StatusCode, target, body)
	}
	return loc
}

// requireQueryParam parses rawURL and returns the value of param, failing
// the test if rawURL doesn't parse or param is absent/empty.
func requireQueryParam(t *testing.T, rawURL, param string) string {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse URL %q: %v", rawURL, err)
	}
	v := u.Query().Get(param)
	if v == "" {
		t.Fatalf("URL %q is missing query param %q", rawURL, param)
	}
	return v
}
