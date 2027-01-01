package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/pkg/secretbox"
	"github.com/lon9/minerva/pkg/secretref"
)

// rotateSecretKeyCommand is the subcommand name: `ai-admin rotate-secret-key`.
const rotateSecretKeyCommand = "rotate-secret-key"

// rewrapStore is what rotateSecretKey needs from the credential repository.
type rewrapStore interface {
	List(ctx context.Context) ([]airepo.Credential, error)
	RewrapSecret(ctx context.Context, id string, old, next secretbox.Sealed) (bool, error)
}

// runRotateSecretKey is the entrypoint for `ai-admin rotate-secret-key`
// (master-key rotation). It needs only the database and the key ring, from the
// same environment the server uses.
func runRotateSecretKey(ctx context.Context, out io.Writer) error {
	databaseURL := os.Getenv("AI_ADMIN_DATABASE_URL")
	if databaseURL == "" {
		return fmt.Errorf("AI_ADMIN_DATABASE_URL is required")
	}
	poolCfg, err := dbconfig.NewPoolConfig(databaseURL, 1, "ai-admin-rotate-secret-key")
	if err != nil {
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()
	return rotateSecretKey(ctx, airepo.NewCredentialRepository(pool), os.Getenv("AI_ADMIN_SECRET_ENCRYPTION_KEY_REF"), out)
}

// rotateSecretKey re-encrypts every stored API key under the first key of
// keySpec. The summary never contains secret material.
func rotateSecretKey(ctx context.Context, store rewrapStore, keySpec string, out io.Writer) error {
	keys, err := secretbox.LoadKeyring(ctx, secretref.NewResolver(), keySpec)
	if err != nil {
		return fmt.Errorf("load secret encryption keys: %w", err)
	}
	rows, err := store.List(ctx)
	if err != nil {
		return fmt.Errorf("list credentials: %w", err)
	}
	items := make([]secretbox.RewrapItem, len(rows))
	for i, row := range rows {
		items[i] = secretbox.RewrapItem{
			ID:     row.ID,
			AAD:    airepo.CredentialSecretAAD(row.Scope, row.ScopeID, row.ID),
			Sealed: row.Secret,
		}
	}
	res, err := secretbox.Rewrap(ctx, keys, items, func(ctx context.Context, it secretbox.RewrapItem, next secretbox.Sealed) (bool, error) {
		return store.RewrapSecret(ctx, it.ID, it.Sealed, next)
	})
	fmt.Fprintf(out, "active_key=%s rewrapped=%d already_current=%d skipped=%d\n",
		keys.ActiveKeyID(), res.Rewrapped, res.AlreadyCurrent, res.Skipped)
	if err != nil {
		return fmt.Errorf("rotate secret key: %w", err)
	}
	return nil
}
