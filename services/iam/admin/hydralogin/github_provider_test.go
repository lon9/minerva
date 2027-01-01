package hydralogin_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

type mockGitHub struct {
	srv       *httptest.Server
	tokenBody string // overrides the token endpoint response when set
	user      string
	emails    string
	gotForm   url.Values
	gotAuth   string
}

func newMockGitHub(t *testing.T) *mockGitHub {
	t.Helper()
	m := &mockGitHub{user: `{"id": 4242, "login": "octocat"}`,
		emails: `[{"email":"old@example.com","primary":false,"verified":true},{"email":"main@example.com","primary":true,"verified":true}]`}
	mux := http.NewServeMux()
	mux.HandleFunc("/login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		m.gotForm = r.PostForm
		if m.tokenBody != "" {
			_, _ = w.Write([]byte(m.tokenBody))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"gho_tok","token_type":"bearer"}`))
	})
	mux.HandleFunc("/api/v3/user", func(w http.ResponseWriter, r *http.Request) {
		m.gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(m.user))
	})
	mux.HandleFunc("/api/v3/user/emails", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(m.emails)) })
	m.srv = httptest.NewServer(mux)
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockGitHub) provider(t *testing.T) *hydralogin.GitHubProvider {
	t.Helper()
	p, err := hydralogin.NewGitHubProvider(hydralogin.GitHubConfig{
		ClientID: "gh-cid", ClientSecret: "gh-secret", RedirectURL: "https://iam.example.com/iam/login/callback",
		BaseURL: m.srv.URL, AllowInsecure: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGitHubProvider_AuthCodeURL(t *testing.T) {
	m := newMockGitHub(t)

	raw, err := m.provider(t).AuthCodeURL(t.Context(), hydralogin.AuthRequest{State: "st", CodeChallenge: "ch"})

	u, _ := url.Parse(raw)
	q := u.Query()
	if err != nil || u.Path != "/login/oauth/authorize" || q.Get("client_id") != "gh-cid" || q.Get("state") != "st" ||
		q.Get("scope") != "read:user user:email" || q.Get("code_challenge") != "ch" {
		t.Fatalf("unexpected URL %s (%v)", raw, err)
	}
}

func TestGitHubProvider_AuthCodeURLDefaultsToGitHubCom(t *testing.T) {
	p, _ := hydralogin.NewGitHubProvider(hydralogin.GitHubConfig{ClientID: "a", ClientSecret: "b", RedirectURL: "https://x/cb"})

	raw, _ := p.AuthCodeURL(t.Context(), hydralogin.AuthRequest{State: "s"})

	if u, _ := url.Parse(raw); u.Host != "github.com" {
		t.Fatalf("host %q", u.Host)
	}
}

func TestGitHubProvider_ExchangeUsesNumericIDAndPrimaryVerifiedEmail(t *testing.T) {
	m := newMockGitHub(t)

	id, err := m.provider(t).Exchange(t.Context(), "code-1", hydralogin.ExchangeParams{CodeVerifier: "ver"})

	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if id.Subject != "4242" || id.Email != "main@example.com" || !id.EmailVerified {
		t.Fatalf("identity: %+v", id)
	}
	if m.gotAuth != "Bearer gho_tok" || m.gotForm.Get("code_verifier") != "ver" || m.gotForm.Get("client_secret") != "gh-secret" {
		t.Fatalf("auth=%q form=%v", m.gotAuth, m.gotForm)
	}
}

func TestGitHubProvider_IgnoresUnverifiedOrNonPrimaryEmails(t *testing.T) {
	m := newMockGitHub(t)
	m.emails = `[{"email":"unverified@example.com","primary":true,"verified":false},{"email":"second@example.com","primary":false,"verified":true}]`

	id, err := m.provider(t).Exchange(t.Context(), "c", hydralogin.ExchangeParams{})

	if err != nil || id.Subject != "4242" || id.Email != "" || id.EmailVerified {
		t.Fatalf("got %+v, %v; want a subject with no email", id, err)
	}
}

func TestGitHubProvider_ExchangeFailures(t *testing.T) {
	for name, mod := range map[string]func(m *mockGitHub){
		"error in 200 body": func(m *mockGitHub) { m.tokenBody = `{"error":"bad_verification_code"}` },
		"no access token":   func(m *mockGitHub) { m.tokenBody = `{}` },
		"user without id":   func(m *mockGitHub) { m.user = `{"login":"x"}` },
	} {
		t.Run(name, func(t *testing.T) {
			m := newMockGitHub(t)
			mod(m)
			if _, err := m.provider(t).Exchange(t.Context(), "c", hydralogin.ExchangeParams{}); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestNewGitHubProvider_RejectsInsecureBaseURLAndMissingFields(t *testing.T) {
	ok := hydralogin.GitHubConfig{ClientID: "a", ClientSecret: "b", RedirectURL: "https://x/cb"}
	bad := ok
	bad.BaseURL = "http://ghe.example.com"
	if _, err := hydralogin.NewGitHubProvider(bad); err == nil {
		t.Error("http base_url: want error")
	}
	bad = ok
	bad.ClientSecret = ""
	if _, err := hydralogin.NewGitHubProvider(bad); err == nil {
		t.Error("no secret: want error")
	}
}
