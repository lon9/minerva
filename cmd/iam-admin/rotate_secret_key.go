package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/pkg/secretbox"
	"github.com/lon9/minerva/pkg/secretref"
	"github.com/lon9/minerva/services/iam/admin"
)

// rotateSecretKeyCommand is the subcommand name: `iam-admin rotate-secret-key`.
const rotateSecretKeyCommand = "rotate-secret-key"

// rewrapStore is what rotateSecretKey needs from the identity provider
// repository.
type rewrapStore interface {
	List(ctx context.Context) ([]repo.IdentityProvider, error)
	RewrapSecret(ctx context.Context, id string, old, next repo.SealedSecret) (bool, error)
}

// runRotateSecretKey is the entrypoint for `iam-admin rotate-secret-key`
// (ADR-0120 master-key rotation). It needs only the database and the key
// ring, so it runs without the rest of IAM Admin's configuration, from the
// same environment (IAM_ADMIN_DATABASE_URL, IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF)
// the server uses.
func runRotateSecretKey(ctx context.Context, out io.Writer) error {
	databaseURL := os.Getenv("IAM_ADMIN_DATABASE_URL")
	keySpec := os.Getenv("IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF")
	if databaseURL == "" {
		return fmt.Errorf("IAM_ADMIN_DATABASE_URL is required")
	}
	poolCfg, err := dbconfig.NewPoolConfig(databaseURL, 1, "iam-admin-rotate-secret-key")
	if err != nil {
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()
	return rotateSecretKey(ctx, repo.NewIdentityProviderRepository(pool), keySpec, out)
}

// rotateSecretKey re-encrypts every stored login IdP client secret under the
// first key of keySpec. The summary never contains secret material.
func rotateSecretKey(ctx context.Context, store rewrapStore, keySpec string, out io.Writer) error {
	keys, err := secretbox.LoadKeyring(ctx, secretref.NewResolver(), keySpec)
	if err != nil {
		return fmt.Errorf("load secret encryption keys: %w", err)
	}
	res, err := admin.ReencryptIdentityProviderSecrets(ctx, store, keys)
	fmt.Fprintf(out, "active_key=%s rewrapped=%d already_current=%d skipped=%d\n",
		keys.ActiveKeyID(), res.Rewrapped, res.AlreadyCurrent, res.Skipped)
	if err != nil {
		return fmt.Errorf("rotate secret key: %w", err)
	}
	return nil
}
