package workloadidentity

import (
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	testIssuer   = "https://kubernetes.default.svc"
	testAudience = "minerva-platform"
	testSubject  = "system:serviceaccount:env-1:web"
)

func newTestKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return key
}

func signToken(t *testing.T, key *rsa.PrivateKey, method jwt.SigningMethod, claims jwt.MapClaims) string {
	t.Helper()
	s, err := jwt.NewWithClaims(method, claims).SignedString(key)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return s
}

func validClaims() jwt.MapClaims {
	return jwt.MapClaims{
		"iss": testIssuer,
		"aud": []string{testAudience},
		"sub": testSubject,
		"exp": time.Now().Add(time.Hour).Unix(),
	}
}

func newTestVerifier(key *rsa.PrivateKey) *TokenVerifier {
	return NewTokenVerifier(TokenVerifierConfig{
		Keyfunc:  func(*jwt.Token) (any, error) { return &key.PublicKey, nil },
		Issuer:   testIssuer,
		Audience: testAudience,
	})
}

func TestTokenVerifier_ReturnsIssuerSubjectAudienceForValidToken(t *testing.T) {
	// Arrange
	key := newTestKey(t)
	v := newTestVerifier(key)

	// Act
	got, err := v.Verify(signToken(t, key, jwt.SigningMethodRS256, validClaims()))

	// Assert
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got.Issuer != testIssuer || got.Subject != testSubject {
		t.Fatalf("got issuer=%q subject=%q", got.Issuer, got.Subject)
	}
	if len(got.Audience) != 1 || got.Audience[0] != testAudience {
		t.Fatalf("got audience=%v", got.Audience)
	}
}

func TestTokenVerifier_RejectsInvalidTokens(t *testing.T) {
	key := newTestKey(t)
	otherKey := newTestKey(t)

	tests := []struct {
		name  string
		token func(t *testing.T) string
	}{
		{"wrong issuer", func(t *testing.T) string {
			c := validClaims()
			c["iss"] = "https://evil.example"
			return signToken(t, key, jwt.SigningMethodRS256, c)
		}},
		{"missing issuer", func(t *testing.T) string {
			c := validClaims()
			delete(c, "iss")
			return signToken(t, key, jwt.SigningMethodRS256, c)
		}},
		{"wrong audience", func(t *testing.T) string {
			c := validClaims()
			c["aud"] = []string{"some-other-service"}
			return signToken(t, key, jwt.SigningMethodRS256, c)
		}},
		{"missing audience", func(t *testing.T) string {
			c := validClaims()
			delete(c, "aud")
			return signToken(t, key, jwt.SigningMethodRS256, c)
		}},
		{"missing subject", func(t *testing.T) string {
			c := validClaims()
			delete(c, "sub")
			return signToken(t, key, jwt.SigningMethodRS256, c)
		}},
		{"expired", func(t *testing.T) string {
			c := validClaims()
			c["exp"] = time.Now().Add(-time.Minute).Unix()
			return signToken(t, key, jwt.SigningMethodRS256, c)
		}},
		{"missing exp", func(t *testing.T) string {
			c := validClaims()
			delete(c, "exp")
			return signToken(t, key, jwt.SigningMethodRS256, c)
		}},
		{"signed by another key", func(t *testing.T) string {
			return signToken(t, otherKey, jwt.SigningMethodRS256, validClaims())
		}},
		{"disallowed algorithm", func(t *testing.T) string {
			return signToken(t, key, jwt.SigningMethodRS512, validClaims())
		}},
		{"alg none", func(t *testing.T) string {
			s, err := jwt.NewWithClaims(jwt.SigningMethodNone, validClaims()).SignedString(jwt.UnsafeAllowNoneSignatureType)
			if err != nil {
				t.Fatalf("sign none: %v", err)
			}
			return s
		}},
		{"garbage", func(t *testing.T) string { return "not-a-jwt" }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			v := newTestVerifier(key)

			// Act
			_, err := v.Verify(tc.token(t))

			// Assert
			if !errors.Is(err, ErrInvalidToken) {
				t.Fatalf("got %v, want ErrInvalidToken", err)
			}
		})
	}
}
