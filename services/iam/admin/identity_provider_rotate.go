package admin

import (
	"context"
	"fmt"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/secretbox"
)

// identityProviderRewrapStore is the subset of *repo.IdentityProviderRepository
// the master-key rotation needs.
type identityProviderRewrapStore interface {
	List(ctx context.Context) ([]repo.IdentityProvider, error)
	RewrapSecret(ctx context.Context, id string, old, next repo.SealedSecret) (bool, error)
}

// ReencryptResult counts what ReencryptIdentityProviderSecrets did to the
// source=api rows (source=config rows hold no ciphertext and are not counted).
type ReencryptResult = secretbox.RewrapResult

// ReencryptIdentityProviderSecrets moves every api-sourced client secret to
// the keyring's active key (master-key rotation, ADR-0120). It is idempotent
// and safe to run while IAM Admin serves traffic: each row is written with a
// compare-and-swap on the ciphertext it read, and replicas keep opening rows
// by their stored key id as long as the old key stays in the keyring.
//
// A row that cannot be opened (unknown key id, tampering) is left untouched
// and reported in the returned error, but does not stop the other rows.
func ReencryptIdentityProviderSecrets(ctx context.Context, store identityProviderRewrapStore, keys *secretbox.Keyring) (ReencryptResult, error) {
	rows, err := store.List(ctx)
	if err != nil {
		return ReencryptResult{}, fmt.Errorf("admin: list identity providers: %w", err)
	}
	var items []secretbox.RewrapItem
	for _, row := range rows {
		if row.Source != repo.IdentityProviderSourceAPI {
			continue
		}
		items = append(items, secretbox.RewrapItem{
			ID:  row.ID,
			AAD: repo.IdentityProviderSecretAAD(row.ID),
			Sealed: secretbox.Sealed{
				Ciphertext: row.SecretCiphertext, Nonce: row.SecretNonce, KeyID: row.SecretKeyID,
			},
		})
	}
	res, err := secretbox.Rewrap(ctx, keys, items, func(ctx context.Context, it secretbox.RewrapItem, next secretbox.Sealed) (bool, error) {
		old := repo.SealedSecret{Ciphertext: it.Sealed.Ciphertext, Nonce: it.Sealed.Nonce, KeyID: it.Sealed.KeyID}
		return store.RewrapSecret(ctx, it.ID, old, repo.SealedSecret{Ciphertext: next.Ciphertext, Nonce: next.Nonce, KeyID: next.KeyID})
	})
	if err != nil {
		return res, fmt.Errorf("identity provider %w", err)
	}
	return res, nil
}
