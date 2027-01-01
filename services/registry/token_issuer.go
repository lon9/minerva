package registry

import (
	"crypto/ecdsa"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// TokenClockSkew backdates nbf so a zot clock a little behind ours still accepts
// a fresh token.
const TokenClockSkew = 30 * time.Second

// DefaultTokenTTL is the lifetime of a docker token (design 4章: 5 minutes).
const DefaultTokenTTL = 5 * time.Minute

// MaxTokenTTL caps the configurable lifetime: a token cannot be revoked, so a
// long one would outlive a role removal.
const MaxTokenTTL = 15 * time.Minute

// ErrInvalidTokenConfig reports a TokenIssuerConfig that cannot issue tokens safely.
var ErrInvalidTokenConfig = errors.New("registry: invalid token issuer config")

// TokenIssuerConfig configures a TokenIssuer.
type TokenIssuerConfig struct {
	// Key signs tokens (ES256); its certificate is zot's bearer `cert`.
	Key *ecdsa.PrivateKey
	// Issuer is the `iss` claim, matching zot's bearer `realm` issuer.
	Issuer string
	// Service is the `aud` claim, matching zot's bearer `service`.
	Service string
	TTL     time.Duration
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// TokenIssuer signs the short-lived Docker Registry v2 bearer tokens.
type TokenIssuer struct {
	cfg TokenIssuerConfig
}

// SignedToken is a token plus the fields the v2 token response reports.
type SignedToken struct {
	Token     string
	ExpiresIn int
	IssuedAt  time.Time
}

// NewTokenIssuer validates cfg and returns an issuer.
func NewTokenIssuer(cfg TokenIssuerConfig) (*TokenIssuer, error) {
	switch {
	case cfg.Key == nil:
		return nil, fmt.Errorf("%w: key is required", ErrInvalidTokenConfig)
	case cfg.Issuer == "":
		return nil, fmt.Errorf("%w: issuer is required", ErrInvalidTokenConfig)
	case cfg.Service == "":
		return nil, fmt.Errorf("%w: service is required", ErrInvalidTokenConfig)
	case cfg.TTL <= 0 || cfg.TTL > MaxTokenTTL:
		return nil, fmt.Errorf("%w: ttl must be in (0, %s]", ErrInvalidTokenConfig, MaxTokenTTL)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &TokenIssuer{cfg: cfg}, nil
}

type accessClaim struct {
	Type    string   `json:"type"`
	Name    string   `json:"name"`
	Actions []string `json:"actions"`
}

// Issue signs a token for subject carrying access. Entries with no granted
// action are kept, as an empty array, so the client sees the refusal.
func (i *TokenIssuer) Issue(subject string, access []Access) (SignedToken, error) {
	jti, err := newJTI()
	if err != nil {
		return SignedToken{}, err
	}
	now := i.cfg.Now()
	claimed := make([]accessClaim, len(access))
	for n, a := range access {
		actions := a.Actions
		if actions == nil {
			actions = []string{}
		}
		claimed[n] = accessClaim{Type: a.Type, Name: a.Name, Actions: actions}
	}
	claims := jwt.MapClaims{
		"iss":    i.cfg.Issuer,
		"sub":    subject,
		"aud":    i.cfg.Service,
		"iat":    now.Unix(),
		"nbf":    now.Add(-TokenClockSkew).Unix(),
		"exp":    now.Add(i.cfg.TTL).Unix(),
		"jti":    jti,
		"access": claimed,
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodES256, claims).SignedString(i.cfg.Key)
	if err != nil {
		return SignedToken{}, fmt.Errorf("registry: sign token: %w", err)
	}
	return SignedToken{Token: token, ExpiresIn: int(i.cfg.TTL.Seconds()), IssuedAt: now}, nil
}

func newJTI() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("registry: generate jti: %w", err)
	}
	return hex.EncodeToString(b), nil
}
