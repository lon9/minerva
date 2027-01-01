package pubsub

// The cached connections of NATSBackend. A dial to a NATS cluster that drops packets lasts until
// its timeout and nats.Connect takes no context, so no dial runs under b.mu or in the caller's
// goroutine: one caller's wait never queues another's, and each ends at its own deadline.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

var errBackendClosed = errors.New("pubsub: nats backend is closed")

// await runs dial, at most one at a time per key, and returns its result or ctx's error,
// whichever comes first. A dial nobody waits for any more still fills the cache.
func (b *NATSBackend) await(ctx context.Context, key string, dial func() (any, error)) (any, error) {
	select {
	case r := <-b.dials.DoChan(key, dial):
		return r.Val, r.Err
	case <-ctx.Done():
		return nil, fmt.Errorf("pubsub: wait for a NATS connection: %w", ctx.Err())
	}
}

func (b *NATSBackend) systemConn(ctx context.Context) (*nats.Conn, error) {
	if conn := b.cachedSystemConn(); conn != nil {
		return conn, nil
	}
	v, err := b.await(ctx, "system", func() (any, error) {
		if conn := b.cachedSystemConn(); conn != nil {
			return conn, nil
		}
		opts := append([]nats.Option{b.cfg.SystemAuth, nats.Timeout(requestTimeout)}, b.cfg.Options...)
		conn, err := nats.Connect(b.cfg.URL, opts...)
		if err != nil {
			return nil, fmt.Errorf("pubsub: connect to system account: %w", err)
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.closed {
			conn.Close()
			return nil, errBackendClosed
		}
		b.sys = conn
		return conn, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*nats.Conn), nil
}

// cachedSystemConn returns the live system connection, dropping a dead one.
func (b *NATSBackend) cachedSystemConn() *nats.Conn {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sys != nil && !b.sys.IsConnected() {
		b.sys.Close()
		b.sys = nil
	}
	return b.sys
}

// jetstreamFor returns the Account's admin JetStream handle, reconnecting when
// the cached connection is gone or past half its credential's life.
func (b *NATSBackend) jetstreamFor(ctx context.Context, acct AccountRef) (jetstream.JetStream, error) {
	if js := b.cachedAccount(acct.PublicKey); js != nil {
		return js, nil
	}
	v, err := b.await(ctx, "account:"+acct.PublicKey, func() (any, error) {
		if js := b.cachedAccount(acct.PublicKey); js != nil {
			return js, nil
		}
		// The dial is shared, so it outlives the caller that started it.
		dialCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
		defer cancel()
		conn, err := ConnectAsAccountAdmin(dialCtx, b.cfg, acct)
		if err != nil {
			return nil, err
		}
		js, err := jetstream.New(conn)
		if err != nil {
			conn.Close()
			return nil, fmt.Errorf("pubsub: jetstream: %w", err)
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.closed {
			conn.Close()
			return nil, errBackendClosed
		}
		b.accounts[acct.PublicKey] = &adminConn{conn: conn, js: js, expires: time.Now().Add(adminUserTTL / 2)}
		return js, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(jetstream.JetStream), nil
}

// cachedAccount returns the Account's usable handle, dropping a stale one.
func (b *NATSBackend) cachedAccount(publicKey string) jetstream.JetStream {
	b.mu.Lock()
	defer b.mu.Unlock()
	c, ok := b.accounts[publicKey]
	if !ok {
		return nil
	}
	if c.conn.IsConnected() && time.Now().Before(c.expires) {
		return c.js
	}
	c.conn.Close()
	delete(b.accounts, publicKey)
	return nil
}
