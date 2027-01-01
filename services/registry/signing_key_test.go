package registry

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"testing"
)

func pemOf(t *testing.T, blockType string, der []byte) []byte {
	t.Helper()
	return pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der})
}

func TestParseSigningKeyAcceptsP256InSEC1AndPKCS8(t *testing.T) {
	// Arrange
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	sec1, _ := x509.MarshalECPrivateKey(key)
	pkcs8, _ := x509.MarshalPKCS8PrivateKey(key)

	for name, in := range map[string][]byte{
		"SEC1":  pemOf(t, "EC PRIVATE KEY", sec1),
		"PKCS8": pemOf(t, "PRIVATE KEY", pkcs8),
	} {
		t.Run(name, func(t *testing.T) {
			// Act
			got, err := ParseSigningKey(in)

			// Assert
			if err != nil || !got.Equal(key) {
				t.Fatalf("ParseSigningKey = (%v, %v), want the same key", got, err)
			}
		})
	}
}

func TestParseSigningKeyRejectsUnsupportedInput(t *testing.T) {
	// Arrange: ES256 needs P-256; a P-384 or RSA key would sign tokens zot's
	// verifier does not expect, so refuse at startup.
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	p384DER, _ := x509.MarshalECPrivateKey(p384)
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	rsaDER, _ := x509.MarshalPKCS8PrivateKey(rsaKey)

	tests := map[string][]byte{
		"empty":   nil,
		"garbage": []byte("not pem"),
		"p384":    pemOf(t, "EC PRIVATE KEY", p384DER),
		"rsa":     pemOf(t, "PRIVATE KEY", rsaDER),
		"bad der": pemOf(t, "EC PRIVATE KEY", []byte("junk")),
	}
	for name, in := range tests {
		t.Run(name, func(t *testing.T) {
			// Act
			_, err := ParseSigningKey(in)

			// Assert
			if !errors.Is(err, ErrInvalidTokenConfig) {
				t.Fatalf("err = %v, want ErrInvalidTokenConfig", err)
			}
		})
	}
}
