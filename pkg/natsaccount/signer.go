package natsaccount

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nkeys"
)

var (
	// ErrKeyNotFound is returned when a key reference has no stored seed.
	ErrKeyNotFound = errors.New("natsaccount: key not found")
	// ErrKeyExists is returned when a key reference already holds a different
	// seed. Keys are never overwritten.
	ErrKeyExists = errors.New("natsaccount: key already exists with a different seed")
)

// KeyStore persists NKey seeds by reference. It is the only place private keys
// live; swapping the implementation (K8s Secret today, KMS later) does not
// touch the signer or its callers.
type KeyStore interface {
	// Get returns the seed, or ErrKeyNotFound.
	Get(ctx context.Context, ref string) ([]byte, error)
	// Put stores the seed. Putting the same seed again is a no-op; a different
	// seed under an existing ref fails with ErrKeyExists.
	Put(ctx context.Context, ref string, seed []byte) error
	// Delete removes the seed. Deleting an absent ref is a no-op.
	Delete(ctx context.Context, ref string) error
}

// AccountKeys identifies a freshly created Account. Only the signing key's seed
// is stored (under SigningKeyRef): users are always issued through the signing
// key, so the Account identity key's private half is discarded.
type AccountKeys struct {
	AccountPublicKey string
	SigningPublicKey string
	SigningKeyRef    string
}

// Signer hides the private keys behind JWT-level operations
// (pubsub-service-design.md 7: 署名鍵はSignerの背後).
type Signer interface {
	// OperatorPublicKey is the operator key the NATS cluster trusts.
	OperatorPublicKey() string
	// NewAccountKeys creates an Account identity and its signing key.
	NewAccountKeys(ctx context.Context) (AccountKeys, error)
	// SignAccount signs Account claims with the operator key.
	SignAccount(ctx context.Context, claims *jwt.AccountClaims) (string, error)
	// SignUser signs user claims with the Account signing key stored under ref.
	// The claims must name the Account in IssuerAccount.
	SignUser(ctx context.Context, signingKeyRef string, claims *jwt.UserClaims) (string, error)
	// SignDeleteRequest signs the operator's request to delete Accounts from the
	// cluster's resolver ($SYS.REQ.CLAIMS.DELETE). The resolver accepts only a
	// self-signed generic claim of a trusted operator key.
	SignDeleteRequest(ctx context.Context, accountPublicKeys []string) (string, error)
	// SigningPublicKey returns the public half of the signing key stored under
	// ref, which the Account JWT must list for the key's users to be accepted.
	SigningPublicKey(ctx context.Context, signingKeyRef string) (string, error)
	// DeleteSigningKey removes an Account's signing key (Account deletion).
	DeleteSigningKey(ctx context.Context, signingKeyRef string) error
}

// KeySigner is the Signer backed by a KeyStore. Signing keys are cached in
// memory after their first use.
type KeySigner struct {
	store    KeyStore
	operator nkeys.KeyPair
	opPub    string

	mu    sync.Mutex
	cache map[string]nkeys.KeyPair
}

var _ Signer = (*KeySigner)(nil)

// NewKeySigner loads the operator key stored under operatorRef. It returns
// ErrKeyNotFound when the key was never created (see EnsureOperatorKey).
func NewKeySigner(ctx context.Context, store KeyStore, operatorRef string) (*KeySigner, error) {
	seed, err := store.Get(ctx, operatorRef)
	if err != nil {
		return nil, fmt.Errorf("natsaccount: load operator key: %w", err)
	}
	kp, err := nkeys.FromSeed(bytes.TrimSpace(seed))
	if err != nil {
		return nil, fmt.Errorf("natsaccount: parse operator seed: %w", err)
	}
	pub, err := kp.PublicKey()
	if err != nil {
		return nil, fmt.Errorf("natsaccount: operator public key: %w", err)
	}
	if !nkeys.IsValidPublicOperatorKey(pub) {
		return nil, fmt.Errorf("natsaccount: key %q is not an operator key", operatorRef)
	}
	return &KeySigner{store: store, operator: kp, opPub: pub, cache: map[string]nkeys.KeyPair{}}, nil
}

// EnsureOperatorKey creates the operator key under ref unless one exists and
// returns its public key. It never rotates an existing key.
func EnsureOperatorKey(ctx context.Context, store KeyStore, ref string) (string, error) {
	seed, err := store.Get(ctx, ref)
	if errors.Is(err, ErrKeyNotFound) {
		kp, err := nkeys.CreateOperator()
		if err != nil {
			return "", fmt.Errorf("natsaccount: create operator key: %w", err)
		}
		if seed, err = kp.Seed(); err != nil {
			return "", fmt.Errorf("natsaccount: operator seed: %w", err)
		}
		// A concurrent creator may win; Put then fails with ErrKeyExists and we
		// adopt the stored key below.
		if err := store.Put(ctx, ref, seed); err != nil && !errors.Is(err, ErrKeyExists) {
			return "", fmt.Errorf("natsaccount: store operator key: %w", err)
		}
		if seed, err = store.Get(ctx, ref); err != nil {
			return "", fmt.Errorf("natsaccount: reload operator key: %w", err)
		}
	} else if err != nil {
		return "", fmt.Errorf("natsaccount: load operator key: %w", err)
	}
	kp, err := nkeys.FromSeed(bytes.TrimSpace(seed))
	if err != nil {
		return "", fmt.Errorf("natsaccount: parse operator seed: %w", err)
	}
	return kp.PublicKey()
}

// OperatorPublicKey implements Signer.
func (s *KeySigner) OperatorPublicKey() string { return s.opPub }

// NewAccountKeys implements Signer.
func (s *KeySigner) NewAccountKeys(ctx context.Context) (AccountKeys, error) {
	account, err := nkeys.CreateAccount()
	if err != nil {
		return AccountKeys{}, fmt.Errorf("natsaccount: create account key: %w", err)
	}
	accountPub, err := account.PublicKey()
	if err != nil {
		return AccountKeys{}, fmt.Errorf("natsaccount: account public key: %w", err)
	}
	signing, err := nkeys.CreateAccount()
	if err != nil {
		return AccountKeys{}, fmt.Errorf("natsaccount: create signing key: %w", err)
	}
	signingPub, err := signing.PublicKey()
	if err != nil {
		return AccountKeys{}, fmt.Errorf("natsaccount: signing public key: %w", err)
	}
	seed, err := signing.Seed()
	if err != nil {
		return AccountKeys{}, fmt.Errorf("natsaccount: signing seed: %w", err)
	}
	// Lowercase so the ref is a valid Kubernetes object name (base32 is A-Z2-7).
	ref := "sk-" + strings.ToLower(signingPub)
	if err := s.store.Put(ctx, ref, seed); err != nil {
		return AccountKeys{}, fmt.Errorf("natsaccount: store signing key: %w", err)
	}
	return AccountKeys{AccountPublicKey: accountPub, SigningPublicKey: signingPub, SigningKeyRef: ref}, nil
}

// SignAccount implements Signer.
func (s *KeySigner) SignAccount(_ context.Context, claims *jwt.AccountClaims) (string, error) {
	token, err := claims.Encode(s.operator)
	if err != nil {
		return "", fmt.Errorf("natsaccount: sign account claims: %w", err)
	}
	return token, nil
}

// SignDeleteRequest implements Signer.
func (s *KeySigner) SignDeleteRequest(_ context.Context, accountPublicKeys []string) (string, error) {
	if len(accountPublicKeys) == 0 {
		return "", errors.New("natsaccount: delete request needs at least one account")
	}
	accounts := make([]string, len(accountPublicKeys))
	for i, key := range accountPublicKeys {
		if !nkeys.IsValidPublicAccountKey(key) {
			return "", fmt.Errorf("natsaccount: %q is not an account public key", key)
		}
		accounts[i] = key
	}
	claims := jwt.NewGenericClaims(s.opPub)
	claims.Data["accounts"] = accounts
	token, err := claims.Encode(s.operator)
	if err != nil {
		return "", fmt.Errorf("natsaccount: sign delete request: %w", err)
	}
	return token, nil
}

// SignUser implements Signer.
func (s *KeySigner) SignUser(ctx context.Context, signingKeyRef string, claims *jwt.UserClaims) (string, error) {
	if claims.IssuerAccount == "" {
		return "", errors.New("natsaccount: user claims must name the issuing account")
	}
	kp, err := s.signingKey(ctx, signingKeyRef)
	if err != nil {
		return "", err
	}
	token, err := claims.Encode(kp)
	if err != nil {
		return "", fmt.Errorf("natsaccount: sign user claims: %w", err)
	}
	return token, nil
}

// SigningPublicKey implements Signer.
func (s *KeySigner) SigningPublicKey(ctx context.Context, signingKeyRef string) (string, error) {
	kp, err := s.signingKey(ctx, signingKeyRef)
	if err != nil {
		return "", err
	}
	pub, err := kp.PublicKey()
	if err != nil {
		return "", fmt.Errorf("natsaccount: signing public key: %w", err)
	}
	return pub, nil
}

// DeleteSigningKey implements Signer.
func (s *KeySigner) DeleteSigningKey(ctx context.Context, signingKeyRef string) error {
	if err := s.store.Delete(ctx, signingKeyRef); err != nil {
		return fmt.Errorf("natsaccount: delete signing key: %w", err)
	}
	s.mu.Lock()
	delete(s.cache, signingKeyRef)
	s.mu.Unlock()
	return nil
}

func (s *KeySigner) signingKey(ctx context.Context, ref string) (nkeys.KeyPair, error) {
	s.mu.Lock()
	kp, ok := s.cache[ref]
	s.mu.Unlock()
	if ok {
		return kp, nil
	}
	seed, err := s.store.Get(ctx, ref)
	if err != nil {
		return nil, fmt.Errorf("natsaccount: load signing key: %w", err)
	}
	kp, err = nkeys.FromSeed(bytes.TrimSpace(seed))
	if err != nil {
		return nil, fmt.Errorf("natsaccount: parse signing seed: %w", err)
	}
	s.mu.Lock()
	s.cache[ref] = kp
	s.mu.Unlock()
	return kp, nil
}

// MemoryKeyStore is an in-memory KeyStore for tests and local development.
type MemoryKeyStore struct {
	mu    sync.Mutex
	seeds map[string][]byte
}

var _ KeyStore = (*MemoryKeyStore)(nil)

// NewMemoryKeyStore returns an empty MemoryKeyStore.
func NewMemoryKeyStore() *MemoryKeyStore {
	return &MemoryKeyStore{seeds: map[string][]byte{}}
}

// Get implements KeyStore.
func (m *MemoryKeyStore) Get(_ context.Context, ref string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	seed, ok := m.seeds[ref]
	if !ok {
		return nil, ErrKeyNotFound
	}
	return bytes.Clone(seed), nil
}

// Put implements KeyStore.
func (m *MemoryKeyStore) Put(_ context.Context, ref string, seed []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.seeds[ref]; ok {
		if !bytes.Equal(existing, seed) {
			return ErrKeyExists
		}
		return nil
	}
	m.seeds[ref] = bytes.Clone(seed)
	return nil
}

// Delete implements KeyStore.
func (m *MemoryKeyStore) Delete(_ context.Context, ref string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.seeds, ref)
	return nil
}

// Len is the number of stored seeds.
func (m *MemoryKeyStore) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.seeds)
}
