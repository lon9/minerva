package safehttp_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/pkg/safehttp"
)

func TestClient_refusesLoopbackUnlessInsecureAllowed(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	defer srv.Close()

	// Act
	_, strictErr := safehttp.New(safehttp.Options{}).Get(srv.URL)
	resp, insecureErr := safehttp.New(safehttp.Options{AllowInsecure: true}).Get(srv.URL)

	// Assert
	if strictErr == nil {
		t.Fatal("loopback target must be refused by the strict client")
	}
	if insecureErr != nil {
		t.Fatalf("insecure client: %v", insecureErr)
	}
	resp.Body.Close()
}

func TestClient_refusesCGNATAndMetadataRanges(t *testing.T) {
	for _, u := range []string{"https://100.100.100.200/", "https://100.64.0.1/", "https://[64:ff9b::7f00:1]/"} {
		if _, err := safehttp.New(safehttp.Options{}).Get(u); err == nil {
			t.Errorf("%s must be refused", u)
		}
	}
}

func TestClient_sameHostRedirectsOnlyRefusesCrossHostRedirect(t *testing.T) {
	// Arrange: a server redirecting to a different host name (same listener).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "http://localhost:"+portOf(r.Host)+"/end", http.StatusFound)
			return
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	start := "http://127.0.0.1:" + portOf(srv.Listener.Addr().String()) + "/start"

	// Act
	_, sameHostErr := safehttp.New(safehttp.Options{AllowInsecure: true, SameHostRedirectsOnly: true}).Get(start)
	resp, anyHostErr := safehttp.New(safehttp.Options{AllowInsecure: true}).Get(start)

	// Assert
	if sameHostErr == nil {
		t.Fatal("a cross-host redirect must be refused when SameHostRedirectsOnly is set")
	}
	if anyHostErr != nil {
		t.Fatalf("default client follows the redirect: %v", anyHostErr)
	}
	resp.Body.Close()
}

func TestCheckURL(t *testing.T) {
	cases := []struct {
		name          string
		raw           string
		allowInsecure bool
		wantErr       bool
	}{
		{"https ok", "https://example.com/x", false, false},
		{"http refused", "http://example.com/x", false, true},
		{"http allowed when insecure", "http://example.com/x", true, false},
		{"relative refused", "/x", false, true},
		{"credentials refused", "https://u:p@example.com/", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := safehttp.CheckURL(c.raw, c.allowInsecure)
			if (err != nil) != c.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, c.wantErr)
			}
		})
	}
}

func portOf(hostport string) string {
	for i := len(hostport) - 1; i >= 0; i-- {
		if hostport[i] == ':' {
			return hostport[i+1:]
		}
	}
	return ""
}
