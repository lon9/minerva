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
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

const (
	// appProofLifetime is how long the App's own signature is good for. GitHub's limit is 10 minutes, and
	// it advises to sign as of a minute ago, for clocks that differ.
	appProofLifetime = 8 * time.Minute
	appProofBackdate = time.Minute
	// tokenMargin is the least time a token has left when it is handed out: git may use it for that long.
	tokenMargin = 10 * time.Minute
)

// appAccess is what a token is asked for, and whether nothing works without it.
var appAccess = map[string]struct {
	level    string
	required bool
}{
	"contents":      {"write", true},
	"pull_requests": {"write", true},
	"issues":        {"write", false},
	"actions":       {"read", false},
}

// app is a GitHub App, whose installation on the repository gives tokens that last an hour.
type app struct {
	id  string
	key *rsa.PrivateKey

	mu      sync.Mutex
	token   string
	expires time.Time
}

// NewGitHubApp returns the Host of a repository, given as owner/name, that signs in as a GitHub App. The id
// is its App ID or client ID, and the key the PEM file that GitHub made for it.
func NewGitHubApp(repository, id, key string) (*GitHub, error) {
	parsed, err := parseAppKey(key)
	if err != nil {
		return nil, err
	}
	g := NewGitHub(repository, "")
	g.app = &app{id: id, key: parsed}
	return g, nil
}

// parseAppKey names no detail of what is wrong: the text is a secret.
func parseAppKey(text string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("the private key of the GitHub App is not a PEM file")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	if parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if key, ok := parsed.(*rsa.PrivateKey); ok {
			return key, nil
		}
	}
	return nil, errors.New("the private key of the GitHub App is not an RSA key")
}

// proof is the JSON Web Token that says that a request comes from the App.
func (a *app) proof(now time.Time) (string, error) {
	claims, err := json.Marshal(map[string]any{
		"iss": a.id, "iat": now.Add(-appProofBackdate).Unix(), "exp": now.Add(appProofLifetime).Unix(),
	})
	if err != nil {
		return "", err
	}
	encode := base64.RawURLEncoding.EncodeToString
	signed := encode([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + encode(claims)
	digest := sha256.Sum256([]byte(signed))
	signature, err := rsa.SignPKCS1v15(rand.Reader, a.key, crypto.SHA256, digest[:])
	if err != nil {
		return "", errors.New("sign as the GitHub App")
	}
	return signed + "." + encode(signature), nil
}

// accessToken is what a request about the repository is sent with now.
func (g *GitHub) accessToken(ctx context.Context) (string, error) {
	if g.app == nil {
		return g.token, nil
	}
	g.app.mu.Lock()
	defer g.app.mu.Unlock()
	if g.app.token != "" && time.Until(g.app.expires) > tokenMargin {
		return g.app.token, nil
	}
	token, expires, err := g.mint(ctx)
	if err != nil {
		// The answer was about the App: whoever asked for something else must not read its status as theirs.
		return "", fault.Mark(errors.New("sign in as the GitHub App: "+err.Error()), fault.KindOf(err))
	}
	g.app.token, g.app.expires = token, expires
	return token, nil
}

// refused drops a token that GitHub no longer accepts, and says whether another one can be had.
func (g *GitHub) refused(token string) bool {
	if g.app == nil {
		return false
	}
	g.app.mu.Lock()
	defer g.app.mu.Unlock()
	if g.app.token == token {
		g.app.token = ""
	}
	return true
}

// mint has GitHub make a token for the one repository, with no more than this application uses.
func (g *GitHub) mint(ctx context.Context) (string, time.Time, error) {
	proof, err := g.app.proof(time.Now())
	if err != nil {
		return "", time.Time{}, err
	}
	body, _, err := g.requestAs(ctx, proof, http.MethodGet, g.repositoryURL()+"/installation", nil, http.StatusOK, maxResponseBytes)
	if refusal := (*refusal)(nil); errors.As(err, &refusal) && refusal.status == http.StatusNotFound {
		return "", time.Time{}, fault.Mark(errors.New("it is not installed on the repository"), fault.Credential)
	}
	if err != nil {
		return "", time.Time{}, err
	}
	var installation struct {
		ID          int64             `json:"id"`
		Permissions map[string]string `json:"permissions"`
	}
	if err := json.Unmarshal(body, &installation); err != nil || installation.ID == 0 {
		return "", time.Time{}, fault.Mark(errors.New("GitHub's answer about the installation cannot be read"), fault.Temporary)
	}
	permissions, err := accessOf(installation.Permissions)
	if err != nil {
		return "", time.Time{}, err
	}
	_, name, _ := strings.Cut(g.repository, "/")
	payload, err := json.Marshal(map[string]any{"repositories": []string{name}, "permissions": permissions})
	if err != nil {
		return "", time.Time{}, err
	}
	body, _, err = g.requestAs(ctx, proof, http.MethodPost, fmt.Sprintf("%s/app/installations/%d/access_tokens", g.APIURL, installation.ID),
		payload, http.StatusCreated, maxResponseBytes)
	if refusal := (*refusal)(nil); errors.As(err, &refusal) && fault.KindOf(err) == fault.Permanent {
		// The installation was changed since it was read.
		return "", time.Time{}, fault.Mark(err, fault.Temporary)
	}
	if err != nil {
		return "", time.Time{}, err
	}
	var made struct {
		Token   string    `json:"token"`
		Expires time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal(body, &made); err != nil || made.Token == "" || made.Expires.IsZero() {
		return "", time.Time{}, fault.Mark(errors.New("GitHub's answer has no token"), fault.Temporary)
	}
	return made.Token, made.Expires, nil
}

// accessOf is what to ask for of what the installation was granted. GitHub refuses to give more.
func accessOf(granted map[string]string) (map[string]string, error) {
	asked := map[string]string{}
	for name, want := range appAccess {
		switch level := granted[name]; {
		case level == "write", level == want.level:
			asked[name] = want.level
		case want.required:
			return nil, fault.Mark(fmt.Errorf("it does not have the permission %s: %s", name, want.level), fault.Credential)
		case level != "":
			asked[name] = level
		}
	}
	return asked, nil
}
