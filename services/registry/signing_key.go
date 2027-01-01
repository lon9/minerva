package registry

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/pem"
	"fmt"
)

// ParseSigningKey reads the token signing key from PEM (SEC1 "EC PRIVATE KEY"
// or PKCS#8). Only P-256 is accepted: it is what ES256 requires.
func ParseSigningKey(pemBytes []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, fmt.Errorf("%w: signing key is not PEM", ErrInvalidTokenConfig)
	}
	var key any
	var err error
	switch block.Type {
	case "EC PRIVATE KEY":
		key, err = x509.ParseECPrivateKey(block.Bytes)
	case "PRIVATE KEY":
		key, err = x509.ParsePKCS8PrivateKey(block.Bytes)
	default:
		return nil, fmt.Errorf("%w: unsupported PEM block %q", ErrInvalidTokenConfig, block.Type)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: parse signing key: %v", ErrInvalidTokenConfig, err)
	}
	ec, ok := key.(*ecdsa.PrivateKey)
	if !ok || ec.Curve != elliptic.P256() {
		return nil, fmt.Errorf("%w: signing key must be an ECDSA P-256 key", ErrInvalidTokenConfig)
	}
	return ec, nil
}
