package workloadidentity

import (
	"fmt"

	"github.com/golang-jwt/jwt/v5"
)

// defaultAllowedAlgorithms are the signing algorithms Kubernetes API servers
// issue service account tokens with. The list is fixed so alg=none and
// algorithm-confusion tokens are rejected before Keyfunc is consulted.
var defaultAllowedAlgorithms = []string{"RS256", "ES256"}

// TokenVerifierConfig configures a TokenVerifier.
type TokenVerifierConfig struct {
	// Keyfunc resolves the Kubernetes issuer's signing key (its JWKS).
	Keyfunc jwt.Keyfunc
	// Issuer is the single trusted Kubernetes service account issuer URL.
	Issuer string
	// Audience is the platform-wide audience projected into workload tokens.
	Audience string
	// AllowedAlgorithms overrides the RS256/ES256 default.
	AllowedAlgorithms []string
}

// TokenVerifier verifies Kubernetes projected ServiceAccountTokens.
type TokenVerifier struct {
	keyfunc  jwt.Keyfunc
	issuer   string
	audience string
	algs     []string
}

func NewTokenVerifier(cfg TokenVerifierConfig) *TokenVerifier {
	algs := cfg.AllowedAlgorithms
	if len(algs) == 0 {
		algs = defaultAllowedAlgorithms
	}
	return &TokenVerifier{keyfunc: cfg.Keyfunc, issuer: cfg.Issuer, audience: cfg.Audience, algs: algs}
}

// Verify checks the signature, alg, iss, aud and exp, and requires a
// non-empty sub. Every failure wraps ErrInvalidToken.
func (v *TokenVerifier) Verify(tokenString string) (VerifiedToken, error) {
	parser := jwt.NewParser(
		jwt.WithValidMethods(v.algs),
		jwt.WithIssuer(v.issuer),
		jwt.WithAudience(v.audience),
		jwt.WithExpirationRequired(),
	)
	claims := jwt.RegisteredClaims{}
	if _, err := parser.ParseWithClaims(tokenString, &claims, v.keyfunc); err != nil {
		return VerifiedToken{}, fmt.Errorf("%w: %v", ErrInvalidToken, err)
	}
	if claims.Subject == "" {
		return VerifiedToken{}, fmt.Errorf("%w: missing sub", ErrInvalidToken)
	}
	return VerifiedToken{Issuer: claims.Issuer, Subject: claims.Subject, Audience: []string(claims.Audience)}, nil
}
