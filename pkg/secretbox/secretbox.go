// Package secretbox encrypts small secrets (such as IdP client secrets) with
// AES-256-GCM before they are stored in the database (ADR-0120 Decision 3).
// Several key generations can be loaded at once, identified by key id, so keys
// can be rotated by re-encrypting under a new active generation.
package secretbox

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/lon9/minerva/pkg/secretref"
)

// KeySize is the required master-key length in bytes (AES-256).
const KeySize = 32

var (
	// ErrUnknownKey reports a sealed value whose key generation is not loaded.
	ErrUnknownKey = errors.New("secretbox: unknown key id")
	// ErrDecrypt reports a wrong key or tampered/corrupt ciphertext.
	ErrDecrypt = errors.New("secretbox: decryption failed")
)

// Sealed is an encrypted value as persisted: ciphertext (including the GCM
// tag), its nonce and the id of the key generation that produced it.
type Sealed struct {
	Ciphertext []byte
	Nonce      []byte
	KeyID      string
}

// Keyring holds the master keys by generation. It is immutable after
// construction.
type Keyring struct {
	activeID string
	aeads    map[string]cipher.AEAD
}

// NewKeyring builds a Keyring; Seal uses the key named activeID.
func NewKeyring(activeID string, keys map[string][]byte) (*Keyring, error) {
	if len(keys) == 0 {
		return nil, errors.New("secretbox: at least one key is required")
	}
	aeads := make(map[string]cipher.AEAD, len(keys))
	for id, key := range keys {
		if id == "" || strings.ContainsAny(id, ".=, ") {
			return nil, fmt.Errorf("secretbox: key id %q must be non-empty and contain none of . = , or space", id)
		}
		if len(key) != KeySize {
			return nil, fmt.Errorf("secretbox: key %q must be %d bytes", id, KeySize)
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, fmt.Errorf("secretbox: key %q: %w", id, err)
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, fmt.Errorf("secretbox: key %q: %w", id, err)
		}
		aeads[id] = aead
	}
	if _, ok := aeads[activeID]; !ok {
		return nil, fmt.Errorf("secretbox: active key %q is not in the keyring", activeID)
	}
	return &Keyring{activeID: activeID, aeads: aeads}, nil
}

// LoadKeyring parses spec, a comma-separated list of "<key_id>=<secret ref>"
// where each reference resolves to a base64 (std) 32-byte key. The first entry
// is the active generation used for new encryption; later entries are kept so
// older values can still be decrypted. Errors never include key material.
func LoadKeyring(ctx context.Context, resolver *secretref.Resolver, spec string) (*Keyring, error) {
	keys := map[string][]byte{}
	var activeID string
	for entry := range strings.SplitSeq(spec, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		id, ref, ok := strings.Cut(entry, "=")
		id, ref = strings.TrimSpace(id), strings.TrimSpace(ref)
		if !ok || id == "" || ref == "" {
			return nil, errors.New("secretbox: key spec entries must be <key_id>=<secret ref>")
		}
		if _, dup := keys[id]; dup {
			return nil, fmt.Errorf("secretbox: duplicate key id %q", id)
		}
		raw, err := resolver.Resolve(ctx, ref)
		if err != nil {
			return nil, fmt.Errorf("secretbox: key %q: %w", id, err)
		}
		key, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			return nil, fmt.Errorf("secretbox: key %q is not valid base64", id)
		}
		keys[id] = key
		if activeID == "" {
			activeID = id
		}
	}
	if activeID == "" {
		return nil, errors.New("secretbox: no encryption keys configured")
	}
	return NewKeyring(activeID, keys)
}

// associatedData binds the key id and the caller's context (for example
// "idp/<provider id>") so a ciphertext cannot be moved to another row or
// purpose. Key ids never contain NUL, so the first NUL ends the key id.
func associatedData(keyID string, aad []byte) []byte {
	out := make([]byte, 0, len(keyID)+1+len(aad))
	out = append(out, keyID...)
	out = append(out, 0)
	return append(out, aad...)
}

// Seal encrypts plaintext under the active key with a fresh random nonce.
// aad identifies what the value belongs to; Open must be given the same bytes.
func (k *Keyring) Seal(plaintext, aad []byte) (Sealed, error) {
	aead := k.aeads[k.activeID]
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return Sealed{}, fmt.Errorf("secretbox: generate nonce: %w", err)
	}
	return Sealed{
		Ciphertext: aead.Seal(nil, nonce, plaintext, associatedData(k.activeID, aad)),
		Nonce:      nonce,
		KeyID:      k.activeID,
	}, nil
}

// Open decrypts s with the key generation it names. The key id and aad are
// bound as additional authenticated data, so swapping either is detected.
func (k *Keyring) Open(s Sealed, aad []byte) ([]byte, error) {
	aead, ok := k.aeads[s.KeyID]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownKey, s.KeyID)
	}
	if len(s.Nonce) != aead.NonceSize() {
		return nil, ErrDecrypt
	}
	pt, err := aead.Open(nil, s.Nonce, s.Ciphertext, associatedData(s.KeyID, aad))
	if err != nil {
		return nil, ErrDecrypt
	}
	return pt, nil
}

// ActiveKeyID returns the key generation used by Seal.
func (k *Keyring) ActiveKeyID() string { return k.activeID }
