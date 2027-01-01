package githubapp

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// StateLifetime is how long an installation state is valid (ADR-0121 Decision 3).
const StateLifetime = 10 * time.Minute

// ErrInvalidState means the state is malformed, forged, expired or for another principal.
var ErrInvalidState = errors.New("githubapp: invalid state")

// StatePayload is what the state binds: the Project the installation will be
// linked to and the principal who started the flow.
type StatePayload struct {
	ProjectID   string `json:"p"`
	PrincipalID string `json:"u"`
	ExpiresAt   int64  `json:"e"`
}

// StateSigner signs and verifies the state passed through GitHub's installation
// round trip. It is stateless; a replay is stopped by the single-use OAuth code
// that must accompany the state.
type StateSigner struct {
	key []byte
	now func() time.Time
}

// NewStateSigner derives the signing key from the App's client secret so it needs
// no setting of its own, and is distinct from the secret itself.
func NewStateSigner(clientSecret string) *StateSigner {
	mac := hmac.New(sha256.New, []byte(clientSecret))
	mac.Write([]byte("minerva github app state v1"))
	return &StateSigner{key: mac.Sum(nil), now: time.Now}
}

// Sign returns "<payload>.<mac>" for the Project and principal.
func (s *StateSigner) Sign(projectID, principalID string) (string, error) {
	raw, err := json.Marshal(StatePayload{ProjectID: projectID, PrincipalID: principalID, ExpiresAt: s.now().Add(StateLifetime).Unix()})
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(raw)
	return body + "." + s.mac(body), nil
}

// Verify checks the signature and expiry and that principalID started the flow.
func (s *StateSigner) Verify(state, principalID string) (StatePayload, error) {
	body, sig, ok := strings.Cut(state, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(s.mac(body))) {
		return StatePayload{}, ErrInvalidState
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return StatePayload{}, ErrInvalidState
	}
	var p StatePayload
	if err := json.Unmarshal(raw, &p); err != nil || p.ProjectID == "" || p.PrincipalID == "" {
		return StatePayload{}, ErrInvalidState
	}
	if s.now().Unix() > p.ExpiresAt || p.PrincipalID != principalID {
		return StatePayload{}, ErrInvalidState
	}
	return p, nil
}

func (s *StateSigner) mac(body string) string {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(body))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}
