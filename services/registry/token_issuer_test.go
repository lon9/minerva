package registry

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

var testNow = time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

func newTestIssuer(t *testing.T, ttl time.Duration) (*TokenIssuer, *ecdsa.PublicKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	issuer, err := NewTokenIssuer(TokenIssuerConfig{
		Key: key, Issuer: "registry-admin", Service: "registry.example.test", TTL: ttl,
		Now: func() time.Time { return testNow },
	})
	if err != nil {
		t.Fatalf("NewTokenIssuer: %v", err)
	}
	return issuer, &key.PublicKey
}

func parseTestToken(t *testing.T, raw string, pub *ecdsa.PublicKey) jwt.MapClaims {
	t.Helper()
	claims := jwt.MapClaims{}
	_, err := jwt.ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) { return pub, nil },
		jwt.WithValidMethods([]string{"ES256"}), jwt.WithTimeFunc(func() time.Time { return testNow }))
	if err != nil {
		t.Fatalf("parse token: %v", err)
	}
	return claims
}

func TestTokenIssuerSignsShortLivedTokenWithAccessClaim(t *testing.T) {
	// Arrange
	issuer, pub := newTestIssuer(t, 5*time.Minute)
	access := []Access{{Type: "repository", Name: testProjectID + "/app", Actions: []string{"pull", "push"}}}

	// Act
	signed, err := issuer.Issue("user-1", access)

	// Assert
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if signed.ExpiresIn != 300 || !signed.IssuedAt.Equal(testNow) {
		t.Fatalf("ExpiresIn/IssuedAt = %d/%v, want 300/%v", signed.ExpiresIn, signed.IssuedAt, testNow)
	}
	claims := parseTestToken(t, signed.Token, pub)
	if claims["iss"] != "registry-admin" || claims["sub"] != "user-1" || claims["aud"] != "registry.example.test" {
		t.Fatalf("iss/sub/aud = %v/%v/%v", claims["iss"], claims["sub"], claims["aud"])
	}
	if exp, _ := claims["exp"].(float64); int64(exp) != testNow.Add(5*time.Minute).Unix() {
		t.Fatalf("exp = %v, want now+5m", claims["exp"])
	}
	if claims["jti"] == "" || claims["jti"] == nil {
		t.Fatalf("jti missing")
	}
	entries, _ := claims["access"].([]any)
	if len(entries) != 1 {
		t.Fatalf("access = %v, want 1 entry", claims["access"])
	}
	entry, _ := entries[0].(map[string]any)
	if entry["type"] != "repository" || entry["name"] != testProjectID+"/app" {
		t.Fatalf("access entry = %v", entry)
	}
	if actions, _ := entry["actions"].([]any); len(actions) != 2 || actions[0] != "pull" || actions[1] != "push" {
		t.Fatalf("actions = %v", entry["actions"])
	}
}

func TestTokenIssuerEncodesEmptyActionsAsEmptyArray(t *testing.T) {
	// Arrange: docker clients read `actions: null` as malformed; fail-closed
	// entries must serialize as [].
	issuer, pub := newTestIssuer(t, 5*time.Minute)

	// Act
	signed, err := issuer.Issue("user-1", []Access{{Type: "repository", Name: testProjectID + "/app"}})

	// Assert
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	entries, _ := parseTestToken(t, signed.Token, pub)["access"].([]any)
	entry, _ := entries[0].(map[string]any)
	if actions, ok := entry["actions"].([]any); !ok || len(actions) != 0 {
		t.Fatalf("actions = %#v, want empty array", entry["actions"])
	}
}

func TestTokenIssuerIssuesUniqueJTIPerToken(t *testing.T) {
	// Arrange
	issuer, pub := newTestIssuer(t, time.Minute)

	// Act
	a, _ := issuer.Issue("u", nil)
	b, _ := issuer.Issue("u", nil)

	// Assert
	if parseTestToken(t, a.Token, pub)["jti"] == parseTestToken(t, b.Token, pub)["jti"] {
		t.Fatal("two tokens share a jti")
	}
}

func TestNewTokenIssuerRejectsInvalidConfig(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tests := []struct {
		name string
		cfg  TokenIssuerConfig
	}{
		{"missing key", TokenIssuerConfig{Issuer: "i", Service: "s", TTL: time.Minute}},
		{"missing issuer", TokenIssuerConfig{Key: key, Service: "s", TTL: time.Minute}},
		{"missing service", TokenIssuerConfig{Key: key, Issuer: "i", TTL: time.Minute}},
		{"non-positive ttl", TokenIssuerConfig{Key: key, Issuer: "i", Service: "s"}},
		{"ttl above ceiling", TokenIssuerConfig{Key: key, Issuer: "i", Service: "s", TTL: time.Hour}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			_, err := NewTokenIssuer(tt.cfg)

			// Assert
			if !errors.Is(err, ErrInvalidTokenConfig) {
				t.Fatalf("err = %v, want ErrInvalidTokenConfig", err)
			}
		})
	}
}

func TestTokenIssuerBackdatesNotBeforeToTolerateClockSkew(t *testing.T) {
	// Arrange
	issuer, pub := newTestIssuer(t, 5*time.Minute)

	// Act
	signed, _ := issuer.Issue("u", nil)

	// Assert
	nbf, _ := parseTestToken(t, signed.Token, pub)["nbf"].(float64)
	if int64(nbf) != testNow.Add(-TokenClockSkew).Unix() {
		t.Fatalf("nbf = %v, want now-%s", nbf, TokenClockSkew)
	}
}
