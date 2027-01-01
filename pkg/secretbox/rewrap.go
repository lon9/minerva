package secretbox

import (
	"context"
	"errors"
	"fmt"
)

// RewrapItem is one stored ciphertext together with the AAD it was sealed
// under. ID only labels the row in errors and in the swap callback.
type RewrapItem struct {
	ID     string
	AAD    []byte
	Sealed Sealed
}

// RewrapResult counts what Rewrap did.
type RewrapResult struct {
	// Rewrapped items were moved to the active key.
	Rewrapped int
	// AlreadyCurrent items were already sealed under the active key.
	AlreadyCurrent int
	// Skipped items were changed by someone else while the rotation ran (swap
	// reported false); they are picked up by the next run.
	Skipped int
}

// RewrapSwapFunc stores next in place of it.Sealed using a compare-and-swap on
// the ciphertext it read. It reports false when the row no longer holds
// it.Sealed.
type RewrapSwapFunc func(ctx context.Context, it RewrapItem, next Sealed) (bool, error)

// Rewrap moves every item to the keyring's active key (master-key rotation).
// It is table-agnostic: the caller lists the rows and supplies the
// compare-and-swap write. It is idempotent and safe to run concurrently with
// readers as long as the old key stays in the keyring.
//
// An item that cannot be opened (unknown key id, wrong AAD, tampering) is left
// untouched and reported in the returned error, without stopping the others. A
// swap error stops the run.
func Rewrap(ctx context.Context, keys *Keyring, items []RewrapItem, swap RewrapSwapFunc) (RewrapResult, error) {
	var res RewrapResult
	var failures []error
	for _, it := range items {
		if it.Sealed.KeyID == keys.ActiveKeyID() {
			res.AlreadyCurrent++
			continue
		}
		plaintext, err := keys.Open(it.Sealed, it.AAD)
		if err != nil {
			failures = append(failures, fmt.Errorf("%q: %w", it.ID, err))
			continue
		}
		next, err := keys.Seal(plaintext, it.AAD)
		if err != nil {
			failures = append(failures, fmt.Errorf("%q: %w", it.ID, err))
			continue
		}
		swapped, err := swap(ctx, it, next)
		if err != nil {
			return res, fmt.Errorf("%q: %w", it.ID, err)
		}
		if swapped {
			res.Rewrapped++
		} else {
			res.Skipped++
		}
	}
	return res, errors.Join(failures...)
}
