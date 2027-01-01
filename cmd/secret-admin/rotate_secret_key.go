package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/secretrepo"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/pkg/secretbox"
	"github.com/lon9/minerva/pkg/secretref"
)

const (
	// rotateSecretKeyCommand is the subcommand: `secret-admin rotate-secret-key`.
	rotateSecretKeyCommand = "rotate-secret-key"
	// rewrapBatch is how many values are held in memory at once.
	rewrapBatch = 200
)

type rewrapStore interface {
	ListForRewrap(ctx context.Context, activeKeyID, afterSecretID string, afterVersion int32, limit int) ([]secretrepo.RewrapRow, error)
	RewrapVersion(ctx context.Context, secretID string, version int32, old, next secretbox.Sealed) (bool, error)
}

// runRotateSecretKey needs only the database and the key ring, from the same
// environment the server uses.
func runRotateSecretKey(ctx context.Context, out io.Writer) error {
	databaseURL := os.Getenv("SECRET_ADMIN_DATABASE_URL")
	if databaseURL == "" {
		return fmt.Errorf("SECRET_ADMIN_DATABASE_URL is required")
	}
	poolCfg, err := dbconfig.NewPoolConfig(databaseURL, 1, "secret-admin-rotate-secret-key")
	if err != nil {
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()
	return rotateSecretKey(ctx, secretrepo.New(pool), os.Getenv("SECRET_ADMIN_SECRET_ENCRYPTION_KEY_REF"), out)
}

// rotateSecretKey re-encrypts every stored value under the first key of keySpec,
// batch by batch in key order. It is safe while the server runs and idempotent.
// A value it cannot open is reported and skipped. The output never contains a
// value.
func rotateSecretKey(ctx context.Context, store rewrapStore, keySpec string, out io.Writer) error {
	keys, err := secretbox.LoadKeyring(ctx, secretref.NewResolver(), keySpec)
	if err != nil {
		return fmt.Errorf("load secret encryption keys: %w", err)
	}
	var total secretbox.RewrapResult
	var failures []error
	var afterID string
	var afterVersion int32
	for {
		rows, err := store.ListForRewrap(ctx, keys.ActiveKeyID(), afterID, afterVersion, rewrapBatch)
		if err != nil {
			failures = append(failures, err)
			break
		}
		if len(rows) == 0 {
			break
		}
		items := make([]secretbox.RewrapItem, len(rows))
		byLabel := make(map[string]secretrepo.RewrapRow, len(rows))
		for i, row := range rows {
			label := fmt.Sprintf("%s/%d", row.SecretID, row.Number)
			byLabel[label] = row
			items[i] = secretbox.RewrapItem{ID: label, AAD: secretrepo.VersionAAD(row.ProjectID, row.SecretID, row.Number), Sealed: row.Sealed}
		}
		swapFailed := false
		res, err := secretbox.Rewrap(ctx, keys, items, func(ctx context.Context, it secretbox.RewrapItem, next secretbox.Sealed) (bool, error) {
			row := byLabel[it.ID]
			ok, err := store.RewrapVersion(ctx, row.SecretID, row.Number, it.Sealed, next)
			swapFailed = swapFailed || err != nil
			return ok, err
		})
		total.Rewrapped += res.Rewrapped
		total.AlreadyCurrent += res.AlreadyCurrent
		total.Skipped += res.Skipped
		if err != nil {
			failures = append(failures, err)
		}
		if swapFailed {
			break
		}
		last := rows[len(rows)-1]
		afterID, afterVersion = last.SecretID, last.Number
	}
	fmt.Fprintf(out, "active_key=%s rewrapped=%d already_current=%d skipped=%d\n",
		keys.ActiveKeyID(), total.Rewrapped, total.AlreadyCurrent, total.Skipped)
	if err := errors.Join(failures...); err != nil {
		return fmt.Errorf("rotate secret key: %w", err)
	}
	return nil
}
