package pubsub_test

import (
	"context"
	"testing"
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/natsaccount"
	"github.com/lon9/minerva/services/pubsub"
)

// tenantNATS is an embedded nats-server in operator mode with the full
// (NATS-based) account resolver, the same shape as the Tenant cluster
// (ADR-0106 Decision 4): Account JWTs reach it only through the system account.
type tenantNATS struct {
	t      testing.TB
	srv    *server.Server
	signer *natsaccount.KeySigner
	// rotated signs with a second operator signing key the server also trusts
	// (ADR-0107).
	rotated *natsaccount.KeySigner
	store   *natsaccount.MemoryKeyStore
	sys     nats.Option
}

func startTenantNATS(t testing.TB, opts ...func(*server.Options)) *tenantNATS {
	t.Helper()
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()
	_, err := natsaccount.EnsureOperatorKey(ctx, store, "operator")
	require.NoError(t, err)
	signer, err := natsaccount.NewKeySigner(ctx, store, "operator")
	require.NoError(t, err)
	_, err = natsaccount.EnsureOperatorKey(ctx, store, "operator-2")
	require.NoError(t, err)
	rotated, err := natsaccount.NewKeySigner(ctx, store, "operator-2")
	require.NoError(t, err)
	// The server trusts a separate identity key; pubsub-admin only ever holds
	// operator signing keys, which the operator JWT lists.
	identity, err := nkeys.CreateOperator()
	require.NoError(t, err)
	identityPub, err := identity.PublicKey()
	require.NoError(t, err)
	operatorClaims := jwt.NewOperatorClaims(identityPub)
	operatorClaims.SigningKeys.Add(signer.OperatorPublicKey(), rotated.OperatorPublicKey())

	sysKeys, err := signer.NewAccountKeys(ctx)
	require.NoError(t, err)
	sysClaims := jwt.NewAccountClaims(sysKeys.AccountPublicKey)
	sysClaims.SigningKeys.Add(sysKeys.SigningPublicKey)
	sysJWT, err := signer.SignAccount(ctx, sysClaims)
	require.NoError(t, err)

	// RenameDeleted is the resolver's allow_delete: Account teardown on project
	// deletion needs it, and the tombstone keeps the JWT for audit.
	resolver, err := server.NewDirAccResolver(t.TempDir(), 1000, time.Minute, server.RenameDeleted)
	require.NoError(t, err)
	require.NoError(t, resolver.Store(sysKeys.AccountPublicKey, sysJWT))

	options := &server.Options{
		Host:             "127.0.0.1",
		Port:             -1,
		NoLog:            true,
		NoSigs:           true,
		JetStream:        true,
		StoreDir:         t.TempDir(),
		TrustedOperators: []*jwt.OperatorClaims{operatorClaims},
		SystemAccount:    sysKeys.AccountPublicKey,
		AccountResolver:  resolver,
	}
	for _, opt := range opts {
		opt(options)
	}
	srv, err := server.NewServer(options)
	require.NoError(t, err)
	go srv.Start()
	require.True(t, srv.ReadyForConnections(10*time.Second), "nats-server did not start")
	t.Cleanup(func() { srv.Shutdown(); srv.WaitForShutdown() })

	kp, err := nkeys.CreateUser()
	require.NoError(t, err)
	pub, _ := kp.PublicKey()
	claims := jwt.NewUserClaims(pub)
	claims.IssuerAccount = sysKeys.AccountPublicKey
	token, err := signer.SignUser(ctx, sysKeys.SigningKeyRef, claims)
	require.NoError(t, err)
	seed, _ := kp.Seed()

	return &tenantNATS{t: t, srv: srv, signer: signer, rotated: rotated, store: store, sys: nats.UserJWTAndSeed(token, string(seed))}
}

func (n *tenantNATS) backend(replicas int) *pubsub.NATSBackend {
	n.t.Helper()
	return pubsub.NewNATSBackend(pubsub.NATSBackendConfig{
		URL:        n.srv.ClientURL(),
		Signer:     n.signer,
		SystemAuth: n.sys,
		Replicas:   replicas,
	})
}

// newProjectAccount creates an Account and pushes its JWT, the precondition of
// every Stream operation.
func (n *tenantNATS) newProjectAccount(b *pubsub.NATSBackend) pubsub.AccountRef {
	n.t.Helper()
	ctx := context.Background()
	keys, err := n.signer.NewAccountKeys(ctx)
	require.NoError(n.t, err)
	token, err := natsaccount.EncodeAccountJWT(ctx, n.signer, natsaccount.AccountSpec{
		Name:        "project",
		PublicKey:   keys.AccountPublicKey,
		SigningKeys: []string{keys.SigningPublicKey},
		Limits: natsaccount.AccountLimits{
			MaxConnections: 10, MaxPayloadBytes: 1 << 20, MaxStreams: 10, MaxConsumers: 10,
		},
	}, time.Now())
	require.NoError(n.t, err)
	require.NoError(n.t, b.PushAccountJWT(ctx, keys.AccountPublicKey, token))
	return pubsub.AccountRef{PublicKey: keys.AccountPublicKey, SigningKeyRef: keys.SigningKeyRef}
}
