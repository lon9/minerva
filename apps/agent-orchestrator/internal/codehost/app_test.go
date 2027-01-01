package codehost

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

var appKey = newAppKey()

func newAppKey() *rsa.PrivateKey {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return key
}

func pemOf(kind string, der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}))
}

// appGitHub answers as GitHub does to an App with one installation.
type appGitHub struct {
	t           *testing.T
	permissions string
	lifetime    time.Duration
	installed   int
	mintStatus  int

	made    int
	revoked map[string]bool
	asked   map[string]any
	used    []string
}

func (f *appGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	switch r.URL.Path {
	case "/repos/o/r/installation":
		f.checkProof(bearer)
		w.WriteHeader(f.installed)
		_, _ = fmt.Fprintf(w, `{"id":42,"permissions":%s}`, f.permissions)
	case "/app/installations/42/access_tokens":
		f.checkProof(bearer)
		f.made++
		f.asked = nil
		_ = json.NewDecoder(r.Body).Decode(&f.asked)
		w.WriteHeader(f.mintStatus)
		_, _ = fmt.Fprintf(w, `{"token":"ghs_%d","expires_at":%q}`, f.made, time.Now().Add(f.lifetime).UTC().Format(time.RFC3339))
	default:
		f.used = append(f.used, bearer)
		if f.revoked[bearer] {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"message":"Bad credentials"}`)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"html_url":"https://github.com/o/r/pull/7"}`)
	}
}

func (f *appGitHub) checkProof(proof string) {
	parts := strings.Split(proof, ".")
	if len(parts) != 3 {
		f.t.Errorf("the App did not sign: %q", proof)
		return
	}
	signature, _ := base64.RawURLEncoding.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&appKey.PublicKey, crypto.SHA256, digest[:], signature); err != nil {
		f.t.Errorf("signature: %v", err)
	}
	var claims struct {
		Iss      string
		Iat, Exp int64
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	_ = json.Unmarshal(raw, &claims)
	now := time.Now().Unix()
	if claims.Iss != "Iv1.app" || claims.Iat >= now || claims.Exp <= now || claims.Exp-claims.Iat > 600 {
		f.t.Errorf("claims = %+v", claims)
	}
}

const everyPermission = `{"contents":"write","pull_requests":"write","issues":"write","actions":"write","metadata":"read","administration":"write"}`

func newAppHost(t *testing.T) (*GitHub, *appGitHub) {
	t.Helper()
	forge := &appGitHub{t: t, permissions: everyPermission, lifetime: time.Hour, installed: http.StatusOK, mintStatus: http.StatusCreated, revoked: map[string]bool{}}
	served := fakeGitHub(t, forge.ServeHTTP)
	host, err := NewGitHubApp("o/r", "Iv1.app", pemOf("RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(appKey)))
	if err != nil {
		t.Fatal(err)
	}
	host.APIURL, host.Client = served.APIURL, served.Client
	return host, forge
}

func TestAnAppSignsInForTheOneRepositoryWithNoMoreThanIsUsed(t *testing.T) {
	host, forge := newAppHost(t)

	remote, err := host.Remote(context.Background())

	if err != nil || remote.Token != "ghs_1" || remote.URL != "https://github.com/o/r.git" {
		t.Fatalf("remote = %+v, err = %v", remote, err)
	}
	if got := fmt.Sprint(forge.asked); got != "map[permissions:map[actions:read contents:write issues:write pull_requests:write] repositories:[r]]" {
		t.Errorf("asked for %s", got)
	}
}

func TestAnAppsTokenIsUsedUntilItIsAboutToEnd(t *testing.T) {
	for name, c := range map[string]struct {
		lifetime time.Duration
		made     int
	}{"new": {time.Hour, 1}, "about to end": {tokenMargin - time.Second, 2}} {
		t.Run(name, func(t *testing.T) {
			host, forge := newAppHost(t)
			forge.lifetime = c.lifetime
			for range 2 {
				if _, err := host.Remote(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			if forge.made != c.made {
				t.Errorf("made %d tokens, want %d", forge.made, c.made)
			}
		})
	}
}

func TestARefusedTokenOfAnAppIsReplacedOnce(t *testing.T) {
	host, forge := newAppHost(t)
	forge.revoked["ghs_1"] = true
	if _, err := host.OpenPullRequest(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(forge.used); got != "[ghs_1 ghs_2]" {
		t.Errorf("used %s", got)
	}

	host, forge = newAppHost(t)
	forge.revoked["ghs_1"], forge.revoked["ghs_2"] = true, true
	if _, err := host.OpenPullRequest(context.Background(), request); fault.KindOf(err) != fault.Credential || len(forge.used) != 2 {
		t.Errorf("err = %v after %d requests", err, len(forge.used))
	}
}

func TestSigningInAsAnAppFails(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*appGitHub)
		kind   fault.Kind
		says   string
	}{
		"not installed":        {func(f *appGitHub) { f.installed = http.StatusNotFound }, fault.Credential, "not installed"},
		"wrong key":            {func(f *appGitHub) { f.installed = http.StatusUnauthorized }, fault.Credential, "401"},
		"GitHub is away":       {func(f *appGitHub) { f.installed = http.StatusBadGateway }, fault.Temporary, "502"},
		"cannot write":         {func(f *appGitHub) { f.permissions = `{"contents":"read","pull_requests":"write"}` }, fault.Credential, "contents"},
		"suspended":            {func(f *appGitHub) { f.mintStatus = http.StatusForbidden }, fault.Credential, "403"},
		"changed at that time": {func(f *appGitHub) { f.mintStatus = http.StatusUnprocessableEntity }, fault.Temporary, "422"},
	} {
		t.Run(name, func(t *testing.T) {
			host, forge := newAppHost(t)
			c.change(forge)
			_, err := host.Remote(context.Background())
			if err == nil || fault.KindOf(err) != c.kind || !strings.Contains(err.Error(), c.says) {
				t.Errorf("kind = %v, err = %v", fault.KindOf(err), err)
			}
		})
	}
}

// The file, the issue or the person asked about would be taken for gone.
func TestAnAppThatIsGoneIsNotTakenForWhatWasAskedAbout(t *testing.T) {
	host, forge := newAppHost(t)
	forge.mintStatus = http.StatusNotFound
	_, err := host.File(context.Background(), "x", 5)
	if err == nil || errors.Is(err, fs.ErrNotExist) || isGone(err) || fault.KindOf(err) != fault.Temporary {
		t.Errorf("err = %v", err)
	}
	if _, err := host.mayWrite(context.Background(), "octo"); err == nil {
		t.Error("nobody may write")
	}
}

func TestAnAppWithoutTheOptionalPermissionsSignsIn(t *testing.T) {
	host, forge := newAppHost(t)
	forge.permissions = `{"contents":"write","pull_requests":"write","issues":"read"}`
	if _, err := host.Remote(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(forge.asked["permissions"]); got != "map[contents:write issues:read pull_requests:write]" {
		t.Errorf("asked for %s", got)
	}
}

func TestTheKeyOfAnAppIsReadAndNeverShown(t *testing.T) {
	der, _ := x509.MarshalPKCS8PrivateKey(appKey)
	if _, err := NewGitHubApp("o/r", "1", pemOf("PRIVATE KEY", der)); err != nil {
		t.Errorf("PKCS #8: %v", err)
	}
	for _, bad := range []string{"sentinel", pemOf("RSA PRIVATE KEY", []byte("sentinel"))} {
		if _, err := NewGitHubApp("o/r", "1", bad); err == nil || strings.Contains(err.Error(), "sentinel") {
			t.Errorf("err = %v", err)
		}
	}
}
