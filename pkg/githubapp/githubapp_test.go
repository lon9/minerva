package githubapp

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func testKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func newTestClient(t *testing.T, h http.Handler) (*Client, *rsa.PrivateKey) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	key := testKey(t)
	c, err := New(Config{AppID: 42, Slug: "minerva-dev", ClientID: "Iv1.abc", ClientSecret: "sekret", PrivateKey: key, APIBase: srv.URL, WebBase: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return c, key
}

func TestNewRejectsIncompleteConfig(t *testing.T) {
	key := testKey(t)
	full := Config{AppID: 1, Slug: "s", ClientID: "c", ClientSecret: "x", PrivateKey: key}
	cases := map[string]func(*Config){
		"app id":        func(c *Config) { c.AppID = 0 },
		"slug":          func(c *Config) { c.Slug = "" },
		"client secret": func(c *Config) { c.ClientSecret = "" },
		"private key":   func(c *Config) { c.PrivateKey = nil },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := full
			mutate(&cfg)
			if _, err := New(cfg); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
	if _, err := New(full); err != nil {
		t.Fatalf("complete config: %v", err)
	}
}

func TestParsePrivateKeyDoesNotEchoTheInput(t *testing.T) {
	_, err := ParsePrivateKey("-----BEGIN RSA PRIVATE KEY-----\nSECRETBYTES\n-----END RSA PRIVATE KEY-----")
	if err == nil || strings.Contains(err.Error(), "SECRETBYTES") {
		t.Fatalf("want a non-echoing error, got %v", err)
	}
	key := testKey(t)
	block := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	if _, err := ParsePrivateKey(string(block)); err != nil {
		t.Fatalf("valid PEM: %v", err)
	}
}

func TestMintInstallationTokenNarrowsToOneRepositoryReadOnly(t *testing.T) {
	var key *rsa.PrivateKey
	var gotBody map[string]any
	c, k := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/app/installations/7/access_tokens" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		raw := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		claims := jwt.RegisteredClaims{}
		if _, err := jwt.ParseWithClaims(raw, &claims, func(*jwt.Token) (any, error) { return &key.PublicKey, nil }, jwt.WithValidMethods([]string{"RS256"})); err != nil {
			t.Errorf("app jwt invalid: %v", err)
		}
		if claims.Issuer != "42" {
			t.Errorf("issuer = %q", claims.Issuer)
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"token":"ghs_abc","expires_at":"2026-10-20T13:00:00Z"}`)
	}))
	key = k

	tok, err := c.MintInstallationToken(context.Background(), 7, 99)
	if err != nil {
		t.Fatal(err)
	}
	if tok.Value != "ghs_abc" || !tok.ExpiresAt.Equal(time.Date(2026, 10, 20, 13, 0, 0, 0, time.UTC)) {
		t.Fatalf("token = %+v", tok)
	}
	ids, _ := gotBody["repository_ids"].([]any)
	perms, _ := gotBody["permissions"].(map[string]any)
	if len(ids) != 1 || ids[0].(float64) != 99 || len(perms) != 1 || perms["contents"] != "read" {
		t.Fatalf("request body = %v, want one repository and contents:read only", gotBody)
	}
}

func TestMintInstallationTokenClassifiesGitHubFailures(t *testing.T) {
	cases := []struct {
		status  int
		message string
		want    error
	}{
		{http.StatusNotFound, "Not Found", ErrInstallationNotFound},
		{http.StatusForbidden, "This GitHub App installation is suspended", ErrInstallationSuspended},
		{http.StatusUnprocessableEntity, "repository not accessible", ErrRepositoryUnavailable},
		{http.StatusUnauthorized, "Bad credentials", ErrAppRejected},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				fmt.Fprintf(w, `{"message":%q}`, tc.message)
			}))
			_, err := c.MintInstallationToken(context.Background(), 7, 99)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestMintInstallationTokenKeepsTransientFailuresRetryable(t *testing.T) {
	for _, status := range []int{http.StatusBadGateway, http.StatusTooManyRequests, http.StatusForbidden} {
		c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			fmt.Fprint(w, `{"message":"rate limit"}`)
		}))
		_, err := c.MintInstallationToken(context.Background(), 7, 99)
		for _, sentinel := range []error{ErrInstallationNotFound, ErrInstallationSuspended, ErrRepositoryUnavailable, ErrAppRejected} {
			if err == nil || errors.Is(err, sentinel) {
				t.Fatalf("status %d: err = %v must be a plain failure", status, err)
			}
		}
	}
}

func TestGetInstallationReportsSuspension(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"id":7,"account":{"login":"acme","type":"Organization"},"repository_selection":"selected","suspended_at":"2026-10-01T00:00:00Z"}`)
	}))
	in, err := c.GetInstallation(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if in.AccountLogin != "acme" || in.AccountType != "Organization" || in.RepositorySelection != "selected" || !in.Suspended {
		t.Fatalf("installation = %+v", in)
	}
}

func TestListInstallationRepositoriesUsesMetadataOnlyToken(t *testing.T) {
	var mintedPerms map[string]any
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/installations/7/access_tokens":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mintedPerms, _ = body["permissions"].(map[string]any)
			fmt.Fprint(w, `{"token":"ghs_list","expires_at":"2026-10-20T13:00:00Z"}`)
		case "/installation/repositories":
			if r.Header.Get("Authorization") != "Bearer ghs_list" {
				t.Errorf("listing must use the installation token, got %q", r.Header.Get("Authorization"))
			}
			fmt.Fprint(w, `{"repositories":[{"id":1,"full_name":"acme/a","private":true},{"id":2,"full_name":"acme/b","private":false}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	repos, err := c.ListInstallationRepositories(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 2 || repos[0] != (Repository{ID: 1, FullName: "acme/a", Private: true}) {
		t.Fatalf("repos = %+v", repos)
	}
	if len(mintedPerms) != 1 || mintedPerms["metadata"] != "read" {
		t.Fatalf("listing token permissions = %v, want metadata:read only", mintedPerms)
	}
}

func TestExchangeOAuthCode(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.URL.Path != "/login/oauth/access_token" || r.Form.Get("client_id") != "Iv1.abc" || r.Form.Get("client_secret") != "sekret" {
			t.Errorf("unexpected exchange %s %v", r.URL.Path, r.Form)
		}
		if r.Form.Get("code") == "good" {
			fmt.Fprint(w, `{"access_token":"ghu_user"}`)
			return
		}
		fmt.Fprint(w, `{"error":"bad_verification_code"}`)
	}))
	got, err := c.ExchangeOAuthCode(context.Background(), "good")
	if err != nil || got != "ghu_user" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := c.ExchangeOAuthCode(context.Background(), "bad"); !errors.Is(err, ErrUserTokenRejected) {
		t.Fatalf("err = %v, want ErrUserTokenRejected", err)
	}
}

func TestUserHasInstallation(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ghu_user" {
			t.Errorf("must call as the user, got %q", r.Header.Get("Authorization"))
		}
		fmt.Fprint(w, `{"installations":[{"id":5},{"id":7}]}`)
	}))
	for id, want := range map[int64]bool{7: true, 8: false} {
		got, err := c.UserHasInstallation(context.Background(), "ghu_user", id)
		if err != nil || got != want {
			t.Fatalf("installation %d: got %v, %v want %v", id, got, err, want)
		}
	}
}

func TestStateSigner(t *testing.T) {
	now := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	s := NewStateSigner("sekret")
	s.now = func() time.Time { return now }
	state, err := s.Sign("prj-1", "user-1")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("round trip", func(t *testing.T) {
		p, err := s.Verify(state, "user-1")
		if err != nil || p.ProjectID != "prj-1" {
			t.Fatalf("got %+v, %v", p, err)
		}
	})
	t.Run("another principal", func(t *testing.T) {
		if _, err := s.Verify(state, "user-2"); !errors.Is(err, ErrInvalidState) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("expired", func(t *testing.T) {
		late := *s
		late.now = func() time.Time { return now.Add(StateLifetime + time.Second) }
		if _, err := late.Verify(state, "user-1"); !errors.Is(err, ErrInvalidState) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("tampered payload", func(t *testing.T) {
		_, sig, _ := strings.Cut(state, ".")
		other, _ := s.Sign("prj-2", "user-1")
		forged, _, _ := strings.Cut(other, ".")
		if _, err := s.Verify(forged+"."+sig, "user-1"); !errors.Is(err, ErrInvalidState) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("another secret", func(t *testing.T) {
		if _, err := NewStateSigner("other").Verify(state, "user-1"); !errors.Is(err, ErrInvalidState) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("garbage", func(t *testing.T) {
		for _, g := range []string{"", "x", "a.b", "."} {
			if _, err := s.Verify(g, "user-1"); !errors.Is(err, ErrInvalidState) {
				t.Fatalf("%q: err = %v", g, err)
			}
		}
	})
}

func TestInstallURL(t *testing.T) {
	c, _ := newTestClient(t, http.NotFoundHandler())
	u := c.InstallURL("a.b")
	if !strings.HasSuffix(u, "/apps/minerva-dev/installations/new?state=a.b") {
		t.Fatalf("url = %s", u)
	}
}
