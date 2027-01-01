package tokenverify_test

import (
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/tokenverify"
)

const (
	testIssuer   = "https://hydra.minerva.internal/"
	testAudience = "minerva-gateway"
)

var errKeyLookupFailed = errors.New("jwks: key lookup failed")

func mustGenerateRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	return key
}

// signedToken builds a JWT signed with signingMethod/key, applying mutate to
// the claims before signing so each test can produce a specific malformed or
// valid token without duplicating the boilerplate.
func signedToken(t *testing.T, signingMethod jwt.SigningMethod, key any, mutate func(*jwt.MapClaims)) string {
	t.Helper()
	claims := jwt.MapClaims{
		"iss": testIssuer,
		"aud": testAudience,
		"exp": time.Now().Add(10 * time.Minute).Unix(),
		"iat": time.Now().Unix(),
		// Nested under "ext", matching real Hydra's JWT access token
		// strategy (design doc 3; confirmed against a real oryd/hydra
		// container - see TestVerifier_Verify_acceptsRealHydraExtClaimShape).
		"ext": map[string]any{
			"principal_type": "user",
			"principal_id":   "user-123",
		},
	}
	if mutate != nil {
		mutate(&claims)
	}
	token := jwt.NewWithClaims(signingMethod, claims)
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signed
}

// extClaims returns the mutable "ext" map from claims built by signedToken,
// for tests that need to tweak principal_type/principal_id specifically.
func extClaims(c *jwt.MapClaims) map[string]any {
	return (*c)["ext"].(map[string]any)
}

func newTestVerifier(pub *rsa.PublicKey) *tokenverify.Verifier {
	return tokenverify.NewVerifier(tokenverify.Config{
		Keyfunc: func(*jwt.Token) (any, error) {
			return pub, nil
		},
		Issuer:            testIssuer,
		Audience:          testAudience,
		AllowedAlgorithms: []string{"RS256"},
	})
}

func TestVerifier_Verify_emptyConfiguredAudienceAcceptsTokenWithNoAudience(t *testing.T) {
	// A Verifier configured with Audience: "" (an unconfigured
	// IAM_AUTHZ_JWT_AUDIENCE, or - the case that surfaced this - a caller
	// like Web Console/CLI whose OAuth2 client never requests/is granted
	// any audience at all, web/e2e/tests/console-flow.spec.ts) must accept
	// a token with no aud claim, per Config.Audience's documented "empty
	// string disables the check" contract.
	key := mustGenerateRSAKey(t)
	v := tokenverify.NewVerifier(tokenverify.Config{
		Keyfunc: func(*jwt.Token) (any, error) {
			return &key.PublicKey, nil
		},
		Issuer:            testIssuer,
		Audience:          "",
		AllowedAlgorithms: []string{"RS256"},
	})
	token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
		delete(*c, "aud")
	})

	principal, err := v.Verify(token)

	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	want := rbac.Principal{Type: rbac.PrincipalUser, ID: "user-123"}
	if principal != want {
		t.Fatalf("principal = %+v, want %+v", principal, want)
	}
}

func TestVerifier_Verify_acceptsValidUserToken(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	token := signedToken(t, jwt.SigningMethodRS256, key, nil)

	// Act
	principal, err := v.Verify(token)

	// Assert
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	want := rbac.Principal{Type: rbac.PrincipalUser, ID: "user-123"}
	if principal != want {
		t.Fatalf("principal = %+v, want %+v", principal, want)
	}
}

func TestVerifier_Verify_acceptsValidServiceAccountToken(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
		ext := extClaims(c)
		ext["principal_type"] = "service_account"
		ext["principal_id"] = "sa-456"
	})

	// Act
	principal, err := v.Verify(token)

	// Assert
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	want := rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-456"}
	if principal != want {
		t.Fatalf("principal = %+v, want %+v", principal, want)
	}
}

func TestVerifier_Verify_rejectsExpiredToken(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
		(*c)["exp"] = time.Now().Add(-1 * time.Minute).Unix()
	})

	// Act
	_, err := v.Verify(token)

	// Assert
	if err == nil {
		t.Fatal("expected expired token to be rejected")
	}
}

func TestVerifier_Verify_rejectsTokenMissingExpClaim(t *testing.T) {
	// Arrange: design doc 3 requires exp verification; a token that omits exp
	// entirely must not be treated as non-expiring.
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
		delete(*c, "exp")
	})

	// Act
	_, err := v.Verify(token)

	// Assert
	if err == nil {
		t.Fatal("expected token without an exp claim to be rejected")
	}
}

func TestVerifier_Verify_rejectsWrongIssuer(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
		(*c)["iss"] = "https://attacker.example/"
	})

	// Act
	_, err := v.Verify(token)

	// Assert
	if err == nil {
		t.Fatal("expected token with wrong issuer to be rejected")
	}
}

func TestVerifier_Verify_rejectsWrongAudience(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
		(*c)["aud"] = "some-other-service"
	})

	// Act
	_, err := v.Verify(token)

	// Assert
	if err == nil {
		t.Fatal("expected token with wrong audience to be rejected")
	}
}

func TestVerifier_Verify_rejectsWrongSigningKey(t *testing.T) {
	// Arrange: token is signed by a key the verifier does not trust.
	trustedKey := mustGenerateRSAKey(t)
	attackerKey := mustGenerateRSAKey(t)
	v := newTestVerifier(&trustedKey.PublicKey)
	token := signedToken(t, jwt.SigningMethodRS256, attackerKey, nil)

	// Act
	_, err := v.Verify(token)

	// Assert
	if err == nil {
		t.Fatal("expected token signed by an untrusted key to be rejected")
	}
}

func TestVerifier_Verify_rejectsAlgNone(t *testing.T) {
	// Arrange: design doc 3 - alg must be fixed via an allowlist to reject
	// "alg: none" tokens (which carry no signature at all).
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	token := signedToken(t, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, nil)

	// Act
	_, err := v.Verify(token)

	// Assert
	if err == nil {
		t.Fatal("expected alg:none token to be rejected")
	}
}

func TestVerifier_Verify_rejectsAlgorithmConfusionHS256(t *testing.T) {
	// Arrange: a classic RS256->HS256 confusion attack, where the attacker
	// signs with HS256 guessing at a secret. This must be rejected purely
	// because HS256 is not in the allowlist, before the keyfunc (which would
	// return the RSA public key) is even relevant.
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	token := signedToken(t, jwt.SigningMethodHS256, []byte("attacker-controlled-secret-guess"), nil)

	// Act
	_, err := v.Verify(token)

	// Assert
	if err == nil {
		t.Fatal("expected HS256 token to be rejected when only RS256 is allowlisted")
	}
}

func TestVerifier_Verify_rejectsMissingPrincipalType(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
		delete(extClaims(c), "principal_type")
	})

	// Act
	_, err := v.Verify(token)

	// Assert
	if err == nil {
		t.Fatal("expected token missing principal_type to be rejected")
	}
}

func TestVerifier_Verify_rejectsUnknownPrincipalType(t *testing.T) {
	// Arrange: design doc 5 - only User and ServiceAccount authenticate via
	// tokens; "group" (or any other value) must not be accepted here even
	// though it is a valid rbac.PrincipalType elsewhere in the system.
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
		extClaims(c)["principal_type"] = "group"
	})

	// Act
	_, err := v.Verify(token)

	// Assert
	if err == nil {
		t.Fatal("expected token with principal_type=group to be rejected")
	}
}

func TestVerifier_Verify_rejectsMissingPrincipalID(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
		delete(extClaims(c), "principal_id")
	})

	// Act
	_, err := v.Verify(token)

	// Assert
	if err == nil {
		t.Fatal("expected token missing principal_id to be rejected")
	}
}

// TestVerifier_Verify_acceptsRealHydraExtClaimShape guards against a
// cross-component mismatch confirmed by running a real oryd/hydra
// container end-to-end (Phase 8 E2E investigation): Ory Hydra's JWT access
// token strategy nests whatever hydralogin.TokenHookHandler returns under
// "session.access_token" into the issued JWT's "ext" claim - not as
// top-level claims. A token shaped exactly like Hydra's real output must be
// accepted.
func TestVerifier_Verify_acceptsRealHydraExtClaimShape(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	claims := jwt.MapClaims{
		"iss": testIssuer,
		"aud": testAudience,
		"exp": time.Now().Add(10 * time.Minute).Unix(),
		"iat": time.Now().Unix(),
		"sub": "user-123",
		"ext": map[string]any{
			"principal_type": "user",
			"principal_id":   "user-123",
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	// Act
	principal, err := v.Verify(signed)

	// Assert
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	want := rbac.Principal{Type: rbac.PrincipalUser, ID: "user-123"}
	if principal != want {
		t.Fatalf("principal = %+v, want %+v", principal, want)
	}
}

func TestVerifier_Verify_rejectsMalformedToken(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)

	// Act
	_, err := v.Verify("not-a-jwt")

	// Assert
	if err == nil {
		t.Fatal("expected a malformed token string to be rejected")
	}
}

func TestVerifier_Verify_propagatesKeyfuncError(t *testing.T) {
	// Arrange: the keyfunc itself fails (e.g. JWKS fetch/lookup error). This
	// must surface as a verification error, not a panic or a silent accept.
	key := mustGenerateRSAKey(t)
	v := tokenverify.NewVerifier(tokenverify.Config{
		Keyfunc: func(*jwt.Token) (any, error) {
			return nil, errKeyLookupFailed
		},
		Issuer:            testIssuer,
		Audience:          testAudience,
		AllowedAlgorithms: []string{"RS256"},
	})
	token := signedToken(t, jwt.SigningMethodRS256, key, nil)

	// Act
	_, err := v.Verify(token)

	// Assert
	if err == nil {
		t.Fatal("expected keyfunc error to propagate as a verification failure")
	}
}
