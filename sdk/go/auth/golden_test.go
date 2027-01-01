package auth_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/sdk/go/auth"
)

// Golden fixtures shared with the other SDK languages (sdk/testdata,
// docs/design/sdk-common-behavior.md).

const exchangePath = "/paas.iam.v1.IamWorkloadIdentityService/ExchangeWorkloadIdentityToken"

type goldenResponse struct {
	Status int            `json:"status"`
	JSON   map[string]any `json:"json"`
}

type goldenRequest struct {
	Path string            `json:"path"`
	Form map[string]string `json:"form"`
}

type resolverCase struct {
	Name     string `json:"name"`
	Explicit *struct {
		ClientID     string `json:"clientId"`
		ClientSecret string `json:"clientSecret"`
	} `json:"explicit"`
	Env         map[string]string           `json:"env"`
	WITokenFile bool                        `json:"wiTokenFile"`
	Store       map[string]map[string]any   `json:"store"`
	Profile     string                      `json:"profile"`
	Responses   map[string][]goldenResponse `json:"responses"`
	Expect      struct {
		Token         string                    `json:"token"`
		Error         bool                      `json:"error"`
		ErrorContains string                    `json:"errorContains"`
		Requests      []goldenRequest           `json:"requests"`
		Store         map[string]map[string]any `json:"store"`
	} `json:"expect"`
}

func TestGolden_Resolver(t *testing.T) {
	var fixture struct {
		Cases []resolverCase `json:"cases"`
	}
	data, err := os.ReadFile("../../testdata/resolver.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) { runResolverCase(t, tc) })
	}
}

// resolveRelativeExpiry rewrites a fixture expiry of "+<n>s" to the absolute
// time n seconds from now.
func resolveRelativeExpiry(t *testing.T, store map[string]map[string]any) {
	t.Helper()
	for _, entry := range store {
		v, ok := entry["expiry"].(string)
		if !ok || !strings.HasPrefix(v, "+") {
			continue
		}
		d, err := time.ParseDuration(v[1:])
		if err != nil {
			t.Fatal(err)
		}
		entry["expiry"] = time.Now().Add(d).UTC().Format(time.RFC3339Nano)
	}
}

func runResolverCase(t *testing.T, tc resolverCase) {
	t.Helper()
	// Arrange
	var mu sync.Mutex
	var got []goldenRequest
	counts := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		req := goldenRequest{Path: r.URL.Path, Form: map[string]string{}}
		if form, err := url.ParseQuery(string(body)); err == nil {
			for k := range form {
				req.Form[k] = form.Get(k)
			}
		}
		queue := tc.Responses["token"]
		if r.URL.Path == exchangePath {
			queue = tc.Responses["exchange"]
		}
		mu.Lock()
		got = append(got, req)
		n := counts[r.URL.Path]
		counts[r.URL.Path]++
		mu.Unlock()
		if len(queue) == 0 {
			t.Errorf("unexpected request to %s", r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		resp := queue[min(n, len(queue)-1)]
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(max(resp.Status, 200))
		_ = json.NewEncoder(w).Encode(resp.JSON)
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	r := &auth.Resolver{
		Profile:            tc.Profile,
		DeviceFlowClientID: "cli",
		DeviceFlowTokenURL: srv.URL + "/token",
		GatewayURL:         srv.URL,
	}
	for k, v := range tc.Env {
		t.Setenv(k, v)
	}
	if tc.Explicit != nil {
		r.ServiceAccount = &auth.ServiceAccountConfig{ClientID: tc.Explicit.ClientID, ClientSecret: tc.Explicit.ClientSecret, TokenURL: srv.URL + "/token"}
	}
	r.WorkloadIdentityTokenPath = filepath.Join(dir, "absent")
	if tc.WITokenFile {
		r.WorkloadIdentityTokenPath = filepath.Join(dir, "wi-token")
		if err := os.WriteFile(r.WorkloadIdentityTokenPath, []byte("proj"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	storePath := filepath.Join(dir, "credentials.json")
	if tc.Store != nil {
		resolveRelativeExpiry(t, tc.Store)
		raw, _ := json.Marshal(tc.Store)
		if err := os.WriteFile(storePath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		r.Store = &auth.Store{Path: storePath}
	}

	// Act
	tok, err := r.Token(context.Background())

	// Assert
	if tc.Expect.Error {
		if err == nil || !strings.Contains(err.Error(), tc.Expect.ErrorContains) {
			t.Fatalf("Token() error = %v, want containing %q", err, tc.Expect.ErrorContains)
		}
	} else if err != nil || tok != tc.Expect.Token {
		t.Fatalf("Token() = %q, %v; want %q", tok, err, tc.Expect.Token)
	}
	if tc.Expect.Requests == nil {
		// not pinned by this case
	} else if len(got) != len(tc.Expect.Requests) {
		t.Fatalf("requests = %+v, want %d", got, len(tc.Expect.Requests))
	}
	for i, want := range tc.Expect.Requests {
		if got[i].Path != want.Path {
			t.Errorf("request %d path = %q, want %q", i, got[i].Path, want.Path)
		}
		for k, v := range want.Form {
			if got[i].Form[k] != v {
				t.Errorf("request %d form[%s] = %q, want %q", i, k, got[i].Form[k], v)
			}
		}
	}
	if tc.Expect.Store != nil {
		raw, err := os.ReadFile(storePath)
		if err != nil {
			t.Fatal(err)
		}
		var saved map[string]map[string]any
		if err := json.Unmarshal(raw, &saved); err != nil {
			t.Fatal(err)
		}
		for profile, fields := range tc.Expect.Store {
			for k, v := range fields {
				if saved[profile][k] != v {
					t.Errorf("saved[%s][%s] = %v, want %v", profile, k, saved[profile][k], v)
				}
			}
		}
	}
}
