package hydralogin

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/lon9/minerva/pkg/secretbox"
)

const (
	loginStateCookieName = "iam_login_state"
	loginStateTTL        = 10 * time.Minute
)

// ErrInvalidLoginState is returned when the login-state cookie is missing,
// forged, expired or does not match the callback's state.
var ErrInvalidLoginState = errors.New("hydralogin: invalid login state")

// LoginState is everything the callback needs to resume a login. It lives in
// a sealed (AES-GCM) cookie on the user's browser rather than in the `state`
// URL parameter, so the PKCE verifier and nonce never reach the front
// channel and the callback is bound to the browser that started the login.
type LoginState struct {
	State          string    `json:"s"` // random value echoed through the IdP, compared on callback
	LoginChallenge string    `json:"c"`
	ProviderID     string    `json:"p"`
	Nonce          string    `json:"n"`
	CodeVerifier   string    `json:"v"`
	Expires        time.Time `json:"e"`
}

// LoginStateCodec seals LoginState into a cookie value and opens it again.
type LoginStateCodec struct {
	Keys   *secretbox.Keyring
	Secure bool // set the Secure cookie attribute (https deployments)
	Now    func() time.Time
}

func (c LoginStateCodec) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// NewLoginState creates a fresh state with random state/nonce/PKCE verifier,
// and returns it with the PKCE S256 challenge for the authorization request.
func (c LoginStateCodec) NewLoginState(loginChallenge, providerID string) (LoginState, string, error) {
	state, err := randomToken()
	if err != nil {
		return LoginState{}, "", err
	}
	nonce, err := randomToken()
	if err != nil {
		return LoginState{}, "", err
	}
	verifier, err := randomToken()
	if err != nil {
		return LoginState{}, "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	return LoginState{
		State: state, LoginChallenge: loginChallenge, ProviderID: providerID,
		Nonce: nonce, CodeVerifier: verifier, Expires: c.now().Add(loginStateTTL),
	}, base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

// loginStateAAD separates login-state cookies from every other sealed value.
var loginStateAAD = secretbox.AAD("idp-login-state")

// SetCookie writes st to w as a sealed cookie.
func (c LoginStateCodec) SetCookie(w http.ResponseWriter, st LoginState) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return fmt.Errorf("hydralogin: marshal login state: %w", err)
	}
	sealed, err := c.Keys.Seal(raw, loginStateAAD)
	if err != nil {
		return fmt.Errorf("hydralogin: seal login state: %w", err)
	}
	value := sealed.KeyID + "." + base64.RawURLEncoding.EncodeToString(sealed.Nonce) + "." + base64.RawURLEncoding.EncodeToString(sealed.Ciphertext)
	http.SetCookie(w, &http.Cookie{
		Name: loginStateCookieName, Value: value, Path: "/iam/login",
		MaxAge: int(loginStateTTL / time.Second), HttpOnly: true, Secure: c.Secure, SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// ClearCookie expires the login-state cookie.
func (c LoginStateCodec) ClearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: loginStateCookieName, Value: "", Path: "/iam/login", MaxAge: -1,
		HttpOnly: true, Secure: c.Secure, SameSite: http.SameSiteLaxMode,
	})
}

// Open reads and verifies the login-state cookie of r against the callback's
// state parameter.
func (c LoginStateCodec) Open(r *http.Request, state string) (LoginState, error) {
	cookie, err := r.Cookie(loginStateCookieName)
	if err != nil {
		return LoginState{}, ErrInvalidLoginState
	}
	keyID, rest, ok := cutDot(cookie.Value)
	if !ok {
		return LoginState{}, ErrInvalidLoginState
	}
	nonceB64, ctB64, ok := cutDot(rest)
	if !ok {
		return LoginState{}, ErrInvalidLoginState
	}
	nonce, err1 := base64.RawURLEncoding.DecodeString(nonceB64)
	ct, err2 := base64.RawURLEncoding.DecodeString(ctB64)
	if err1 != nil || err2 != nil {
		return LoginState{}, ErrInvalidLoginState
	}
	raw, err := c.Keys.Open(secretbox.Sealed{KeyID: keyID, Nonce: nonce, Ciphertext: ct}, loginStateAAD)
	if err != nil {
		return LoginState{}, ErrInvalidLoginState
	}
	var st LoginState
	if err := json.Unmarshal(raw, &st); err != nil {
		return LoginState{}, ErrInvalidLoginState
	}
	if state == "" || st.State != state || !c.now().Before(st.Expires) {
		return LoginState{}, ErrInvalidLoginState
	}
	return st, nil
}

func cutDot(s string) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == '.' {
			return s[:i], s[i+1:], true
		}
	}
	return "", "", false
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("hydralogin: random token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
