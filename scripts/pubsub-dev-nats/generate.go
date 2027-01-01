package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nkeys"

	"github.com/lon9/minerva/pkg/natsaccount"
)

const (
	operatorJWTFile = "operator.jwt"
	confFile        = "nats.conf"
	sysCredsFile    = "sys.creds"

	// containerDir is where docker-compose.yml mounts the output directory in
	// the nats-tenant container; the generated conf refers to it by this path.
	containerDir = "/etc/nats-tenant"
)

// setup is the key material of one Tenant NATS operator-mode installation.
type setup struct {
	operatorJWT string
	sysPub      string
	sysJWT      string // the system account's JWT, signed by the operator identity key
	sysCreds    []byte // a system user's .creds file (what pubsub-admin connects with)
}

// operatorKeys names where the two kinds of operator key live (ADR-0107). The
// identity key is the trust root listed in the servers' operator JWT; it signs
// only that JWT and the system account, and pubsub-admin never reads it, so
// its store can be a namespace pubsub-admin has no access to. The signing key
// is what pubsub-admin signs Account JWTs with (PUBSUB_ADMIN_OPERATOR_KEY_REF).
type operatorKeys struct {
	identity    natsaccount.KeyStore
	identityRef string
	signing     natsaccount.KeyStore
	signingRef  string
}

// buildSetup creates the operator JWT, the system account and a system user.
// Both operator keys are created on first use. The system account's and user's
// keys are generated here and kept nowhere else, so callers must not call it
// again for a cluster that already runs on an earlier result.
func buildSetup(ctx context.Context, keys operatorKeys) (setup, error) {
	if _, err := natsaccount.EnsureOperatorKey(ctx, keys.identity, keys.identityRef); err != nil {
		return setup{}, err
	}
	if _, err := natsaccount.EnsureOperatorKey(ctx, keys.signing, keys.signingRef); err != nil {
		return setup{}, err
	}
	identitySigner, err := natsaccount.NewKeySigner(ctx, keys.identity, keys.identityRef)
	if err != nil {
		return setup{}, err
	}
	signingSigner, err := natsaccount.NewKeySigner(ctx, keys.signing, keys.signingRef)
	if err != nil {
		return setup{}, err
	}
	operator, err := loadKey(ctx, keys.identity, keys.identityRef)
	if err != nil {
		return setup{}, err
	}

	sys, err := nkeys.CreateAccount()
	if err != nil {
		return setup{}, fmt.Errorf("create system account key: %w", err)
	}
	sysPub, err := sys.PublicKey()
	if err != nil {
		return setup{}, fmt.Errorf("system account public key: %w", err)
	}

	operatorClaims := jwt.NewOperatorClaims(identitySigner.OperatorPublicKey())
	operatorClaims.SigningKeys.Add(signingSigner.OperatorPublicKey())
	operatorClaims.SystemAccount = sysPub
	operatorJWT, err := operatorClaims.Encode(operator)
	if err != nil {
		return setup{}, fmt.Errorf("encode operator jwt: %w", err)
	}
	sysJWT, err := identitySigner.SignAccount(ctx, jwt.NewAccountClaims(sysPub))
	if err != nil {
		return setup{}, err
	}

	user, err := nkeys.CreateUser()
	if err != nil {
		return setup{}, fmt.Errorf("create system user key: %w", err)
	}
	userPub, err := user.PublicKey()
	if err != nil {
		return setup{}, fmt.Errorf("system user public key: %w", err)
	}
	userSeed, err := user.Seed()
	if err != nil {
		return setup{}, fmt.Errorf("system user seed: %w", err)
	}
	userJWT, err := jwt.NewUserClaims(userPub).Encode(sys)
	if err != nil {
		return setup{}, fmt.Errorf("encode system user jwt: %w", err)
	}
	creds, err := jwt.FormatUserConfig(userJWT, userSeed)
	if err != nil {
		return setup{}, fmt.Errorf("format system creds: %w", err)
	}
	return setup{operatorJWT: operatorJWT, sysPub: sysPub, sysJWT: sysJWT, sysCreds: creds}, nil
}

// generate writes the Tenant NATS operator-mode files into outDir: the
// operator JWT, the system account's JWT preloaded into the full resolver, a
// system user's .creds file and nats.conf. It does nothing when outDir already
// holds a complete set, because the system account's keys are not kept
// anywhere else: regenerating would orphan the resolver state a running
// Tenant NATS already has.
func generate(ctx context.Context, keys operatorKeys, outDir string) (created bool, err error) {
	if complete(outDir) {
		return false, nil
	}
	s, err := buildSetup(ctx, keys)
	if err != nil {
		return false, err
	}

	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return false, fmt.Errorf("create %s: %w", outDir, err)
	}
	// nats.conf goes last: complete() keys off it, so an interrupted run is
	// redone rather than mistaken for a finished one.
	for _, f := range []struct {
		name string
		data []byte
	}{
		{operatorJWTFile, []byte(s.operatorJWT)},
		{sysCredsFile, s.sysCreds},
		{confFile, []byte(natsConf(s.sysPub, s.sysJWT))},
	} {
		if err := os.WriteFile(filepath.Join(outDir, f.name), f.data, 0o600); err != nil {
			return false, fmt.Errorf("write %s: %w", f.name, err)
		}
	}
	return true, nil
}

func complete(outDir string) bool {
	for _, name := range []string{operatorJWTFile, sysCredsFile, confFile} {
		if _, err := os.Stat(filepath.Join(outDir, name)); errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	return true
}

// natsConf is the Tenant NATS server conf: operator mode with a full resolver
// that accepts deletes (PurgeProject removes Accounts, ADR-0106) and JetStream.
// Unlike deploy/dev/compose/nats/nats.conf it needs no fsync-on-every-write: dev data is
// disposable.
func natsConf(sysPub, sysJWT string) string {
	return fmt.Sprintf(`port: 4222
http: 8222
operator: %[1]s/%[2]s
system_account: %[3]s
resolver {
  type: full
  dir: /data/jwt
  allow_delete: true
  interval: "2m"
}
resolver_preload {
  %[3]s: %[4]s
}
jetstream {
  store_dir: /data/js
}
`, containerDir, operatorJWTFile, sysPub, sysJWT)
}

// loadKey reads the NKey seed stored under ref.
func loadKey(ctx context.Context, store natsaccount.KeyStore, ref string) (nkeys.KeyPair, error) {
	seed, err := store.Get(ctx, ref)
	if err != nil {
		return nil, fmt.Errorf("load key %q: %w", ref, err)
	}
	kp, err := nkeys.FromSeed(bytes.TrimSpace(seed))
	if err != nil {
		return nil, fmt.Errorf("parse seed of key %q: %w", ref, err)
	}
	return kp, nil
}
