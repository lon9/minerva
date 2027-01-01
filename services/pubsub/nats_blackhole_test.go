package pubsub_test

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/nats-io/nats.go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/natsaccount"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/services/pubsub"
)

// silentNATS accepts connections and never says anything, as a halted machine behind a dropping
// network does: a dial ends only with its own timeout. A stopped server refuses at once and
// shows none of this.
func silentNATS(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	var mu sync.Mutex
	var held []net.Conn
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		_ = l.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range held {
			_ = c.Close()
		}
	})
	return "nats://" + l.Addr().String()
}

func silentBackend(t *testing.T, dialTimeout time.Duration) (*pubsub.NATSBackend, func() pubsub.AccountRef) {
	t.Helper()
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()
	_, err := natsaccount.EnsureOperatorKey(ctx, store, "operator")
	require.NoError(t, err)
	signer, err := natsaccount.NewKeySigner(ctx, store, "operator")
	require.NoError(t, err)
	b := pubsub.NewNATSBackend(pubsub.NATSBackendConfig{
		URL:        silentNATS(t),
		Signer:     signer,
		SystemAuth: nats.UserInfo("sys", "sys"),
		Options:    []nats.Option{nats.Timeout(dialTimeout)},
	})
	t.Cleanup(b.Close)
	return b, func() pubsub.AccountRef {
		keys, err := signer.NewAccountKeys(ctx)
		require.NoError(t, err)
		return pubsub.AccountRef{PublicKey: keys.AccountPublicKey, SigningKeyRef: keys.SigningKeyRef}
	}
}

// Dials to different Accounts must not queue behind one another: with one lock held across the
// dial, a publish waits for every other caller's timeout first.
func TestNATSBackend_DialsToASilentServerDoNotQueue(t *testing.T) {
	const callers, dialTimeout = 5, time.Second
	b, newAccount := silentBackend(t, dialTimeout)
	accounts := make([]pubsub.AccountRef, callers)
	for i := range accounts {
		accounts[i] = newAccount()
	}

	start := time.Now()
	var wg sync.WaitGroup
	for _, acct := range accounts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.PublishMessage(context.Background(), acct, "orders", []byte("x"), nil)
			assert.Error(t, err)
		}()
	}
	wg.Wait()

	require.Less(t, time.Since(start), 3*dialTimeout)
}

// A caller's deadline ends the wait for a dial, its own or another caller's.
func TestNATSBackend_PublishReturnsAtTheCallersDeadlineWhileDialing(t *testing.T) {
	b, newAccount := silentBackend(t, 3*time.Second)
	acct := newAccount()

	for range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		start := time.Now()

		_, err := b.PublishMessage(ctx, acct, "orders", []byte("x"), nil)

		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Less(t, time.Since(start), time.Second)
	}
}

// publishThrough is the Service's publish path reduced to the NATS call, so the code a caller
// sees is the one for the error the real backend returns.
type publishThrough struct {
	pubsub.Ops
	backend *pubsub.NATSBackend
	acct    pubsub.AccountRef
}

func (p publishThrough) PublishMessage(ctx context.Context, in pubsub.PublishInput) (uint64, error) {
	return p.backend.PublishMessage(ctx, p.acct, "orders", in.Data, nil)
}

func TestServer_PublishToASilentNATSIsUnavailable(t *testing.T) {
	b, newAccount := silentBackend(t, 100*time.Millisecond)
	s := pubsub.NewServer(publishThrough{backend: b, acct: newAccount()}, authztest.NewAllowAllPermissionChecker())

	_, err := s.PublishMessage(connecttest.WithRequest(t, context.Background(), withCaller(&pubsubv1.PublishMessageRequest{
		ProjectId: testProject, TopicId: testTopic, Data: []byte("x"),
	})))

	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
}
