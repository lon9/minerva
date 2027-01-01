package auditarchive

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
)

const (
	pemPrivateKey = "PRIVATE KEY"
	pemPublicKey  = "PUBLIC KEY"

	// keyIDDigestBytes is how much of the public key's SHA-256 the key id keeps.
	keyIDDigestBytes = 8
)

// KeySet maps a key id to the public key that verifies its signatures. Older
// keys stay in the set after rotation so past manifests keep verifying.
type KeySet map[string]ed25519.PublicKey

// KeyIDFor derives the key id from the public key alone, so the id does not
// depend on where the key is stored (a K8s Secret today, a KMS later).
func KeyIDFor(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return "ed25519-" + hex.EncodeToString(sum[:keyIDDigestBytes])
}

// Ed25519Signer signs with an in-memory Ed25519 private key.
type Ed25519Signer struct {
	priv  ed25519.PrivateKey
	keyID string
}

var _ Signer = (*Ed25519Signer)(nil)

func NewEd25519Signer(priv ed25519.PrivateKey) *Ed25519Signer {
	return &Ed25519Signer{priv: priv, keyID: KeyIDFor(priv.Public().(ed25519.PublicKey))}
}

func (s *Ed25519Signer) KeyID() string { return s.keyID }

func (s *Ed25519Signer) Sign(message []byte) ([]byte, error) {
	return ed25519.Sign(s.priv, message), nil
}

// PublicKey returns the verifying key.
func (s *Ed25519Signer) PublicKey() ed25519.PublicKey {
	return s.priv.Public().(ed25519.PublicKey)
}

// PublicKeyPEM is the verifying key in PKIX PEM.
func (s *Ed25519Signer) PublicKeyPEM() ([]byte, error) {
	return MarshalPublicKeyPEM(s.PublicKey())
}

// MarshalPrivateKeyPEM encodes priv as PKCS#8 PEM.
func MarshalPrivateKeyPEM(priv ed25519.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("auditarchive: marshal private key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: pemPrivateKey, Bytes: der}), nil
}

// MarshalPublicKeyPEM encodes pub as PKIX PEM, the form published to tenants.
func MarshalPublicKeyPEM(pub ed25519.PublicKey) ([]byte, error) {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, fmt.Errorf("auditarchive: marshal public key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: pemPublicKey, Bytes: der}), nil
}

// ParseSignerPEM loads a signer from a PKCS#8 PEM Ed25519 private key.
func ParseSignerPEM(data []byte) (*Ed25519Signer, error) {
	block, _ := pem.Decode(data)
	if block == nil || block.Type != pemPrivateKey {
		return nil, errors.New("auditarchive: no PRIVATE KEY PEM block")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("auditarchive: parse private key: %w", err)
	}
	priv, ok := key.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("auditarchive: private key is %T, want Ed25519", key)
	}
	return NewEd25519Signer(priv), nil
}

// ParsePublicKeyPEM loads an Ed25519 public key from PKIX PEM.
func ParsePublicKeyPEM(data []byte) (ed25519.PublicKey, error) {
	block, _ := pem.Decode(data)
	if block == nil || block.Type != pemPublicKey {
		return nil, errors.New("auditarchive: no PUBLIC KEY PEM block")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("auditarchive: parse public key: %w", err)
	}
	pub, ok := key.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("auditarchive: public key is %T, want Ed25519", key)
	}
	return pub, nil
}

// PublicKey is one entry of a published key bundle: the key, its derived id and
// the PEM block it came from.
type PublicKey struct {
	KeyID string
	Key   ed25519.PublicKey
	PEM   []byte
}

// ParsePublicKeysPEM reads every block of a PEM bundle as an Ed25519 public key,
// in file order, so retired keys can stay in the file beside the current one. A
// bundle with no key, or with any block that is not a public key (a private key
// pasted by mistake included), is refused: this is what gets served to tenants.
func ParsePublicKeysPEM(data []byte) ([]PublicKey, error) {
	var out []PublicKey
	rest := data
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		encoded := pem.EncodeToMemory(block)
		pub, err := ParsePublicKeyPEM(encoded)
		if err != nil {
			return nil, fmt.Errorf("auditarchive: key %d of the bundle: %w", len(out)+1, err)
		}
		out = append(out, PublicKey{KeyID: KeyIDFor(pub), Key: pub, PEM: encoded})
	}
	if len(out) == 0 {
		return nil, errors.New("auditarchive: no public key in the bundle")
	}
	return out, nil
}
