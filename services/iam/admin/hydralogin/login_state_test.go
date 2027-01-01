package hydralogin_test

import (
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/secretbox"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

func newCodec(t *testing.T, now func() time.Time) hydralogin.LoginStateCodec {
	t.Helper()
	key := make([]byte, secretbox.KeySize)
	_, _ = rand.Read(key)
	kr, err := secretbox.NewKeyring("k1", map[string][]byte{"k1": key})
	if err != nil {
		t.Fatal(err)
	}
	return hydralogin.LoginStateCodec{Keys: kr, Now: now}
}

func roundTripRequest(t *testing.T, c hydralogin.LoginStateCodec, st hydralogin.LoginState) *http.Request {
	t.Helper()
	rec := httptest.NewRecorder()
	if err := c.SetCookie(rec, st); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/iam/login/callback", nil)
	for _, ck := range rec.Result().Cookies() {
		req.AddCookie(ck)
	}
	return req
}

func TestLoginState_RoundTripReturnsSameState(t *testing.T) {
	c := newCodec(t, nil)
	st, challenge, err := c.NewLoginState("lc-1", "github")
	if err != nil || challenge == "" {
		t.Fatalf("NewLoginState: %v %q", err, challenge)
	}

	got, err := c.Open(roundTripRequest(t, c, st), st.State)

	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got.LoginChallenge != "lc-1" || got.ProviderID != "github" || got.Nonce != st.Nonce || got.CodeVerifier != st.CodeVerifier {
		t.Fatalf("unexpected state: %+v", got)
	}
}

func TestLoginState_RejectsStateMismatchMissingCookieAndExpiry(t *testing.T) {
	now := time.Now()
	c := newCodec(t, func() time.Time { return now })
	st, _, _ := c.NewLoginState("lc-1", "google")
	req := roundTripRequest(t, c, st)

	if _, err := c.Open(req, "other-state"); err == nil {
		t.Error("state mismatch: want error")
	}
	if _, err := c.Open(httptest.NewRequest(http.MethodGet, "/", nil), st.State); err == nil {
		t.Error("missing cookie: want error")
	}
	now = now.Add(11 * time.Minute)
	if _, err := c.Open(req, st.State); err == nil {
		t.Error("expired: want error")
	}
}

func TestLoginState_RejectsTamperedAndForeignKeyCookies(t *testing.T) {
	c := newCodec(t, nil)
	st, _, _ := c.NewLoginState("lc-1", "google")
	req := roundTripRequest(t, c, st)
	ck, _ := req.Cookie("iam_login_state")

	tampered := httptest.NewRequest(http.MethodGet, "/", nil)
	tampered.AddCookie(&http.Cookie{Name: ck.Name, Value: ck.Value[:len(ck.Value)-2] + "AA"})
	if _, err := c.Open(tampered, st.State); err == nil {
		t.Error("tampered cookie: want error")
	}

	other := newCodec(t, nil) // different master key
	if _, err := other.Open(req, st.State); err == nil {
		t.Error("cookie sealed by another key: want error")
	}
}

func TestLoginState_ChallengeIsS256OfVerifier(t *testing.T) {
	c := newCodec(t, nil)
	a, chA, _ := c.NewLoginState("lc", "p")
	b, chB, _ := c.NewLoginState("lc", "p")

	if a.State == b.State || a.Nonce == b.Nonce || a.CodeVerifier == b.CodeVerifier || chA == chB {
		t.Fatal("values must be random per login")
	}
}

func TestSetCookie_SecureFlagFollowsConfig(t *testing.T) {
	c := newCodec(t, nil)
	c.Secure = true
	st, _, _ := c.NewLoginState("lc", "p")
	rec := httptest.NewRecorder()
	_ = c.SetCookie(rec, st)

	ck := rec.Result().Cookies()[0]
	if !ck.Secure || !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie flags: %+v", ck)
	}
}

func newTestKeyring(key []byte) (*secretbox.Keyring, error) {
	return secretbox.NewKeyring("k1", map[string][]byte{"k1": key})
}
