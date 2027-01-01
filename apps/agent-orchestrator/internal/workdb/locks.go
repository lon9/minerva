package workdb

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// The locks are advisory locks of a session: they are held over calls to other services, which no
// transaction may be, and end with the connection of a process that is gone. Each has a connection of its
// own, outside the pool: whoever holds or waits for one still needs the pool.
const leaderLock = schemaLock + 1

var lockKeys = map[work.LockName]int64{work.LockMerging: schemaLock + 2, work.LockRepository: schemaLock + 3}

// unlockTimeout bounds the release of a lock. Closing the connection releases it too.
const unlockTimeout = 5 * time.Second

// keepalives have the server notice within half a minute that a host is gone, and give its locks up. They
// do nothing over a local socket.
var keepalives = map[string]string{"tcp_keepalives_idle": "10", "tcp_keepalives_interval": "5", "tcp_keepalives_count": "3"}

func (s *Store) lockConnection(ctx context.Context) (*pgx.Conn, error) {
	config := s.pool.Config().ConnConfig
	for name, value := range keepalives {
		config.RuntimeParams[name] = value
	}
	return pgx.ConnectConfig(ctx, config)
}

func closeConnection(conn *pgx.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), unlockTimeout)
	defer cancel()
	_ = conn.Close(ctx)
}

// Lock implements work.Store. Of one process only one asks the database at a time.
func (s *Store) Lock(ctx context.Context, name work.LockName) (work.Lock, error) {
	key, known := lockKeys[name]
	if !known {
		return nil, fmt.Errorf("unknown lock %q", name)
	}
	gate := s.gates[name]
	select {
	case gate <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	conn, err := s.lockConnection(ctx)
	if err == nil {
		if _, err = conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, key); err != nil {
			closeConnection(conn)
		}
	}
	if err != nil {
		<-gate
		return nil, fmt.Errorf("take the lock %s: %w", name, err)
	}
	return &sessionLock{conn: conn, release: sync.OnceFunc(func() {
		ctx, cancel := context.WithTimeout(context.Background(), unlockTimeout)
		defer cancel()
		// So that it is free when this returns, not only when the server has seen the connection close.
		_, _ = conn.Exec(ctx, `SELECT pg_advisory_unlock($1)`, key)
		closeConnection(conn)
		<-gate
	})}, nil
}

type sessionLock struct {
	conn    *pgx.Conn
	release func()
}

// Check implements work.Lock: the lock is held while its session is there.
func (l *sessionLock) Check(ctx context.Context) error { return l.conn.Ping(ctx) }

// Release implements work.Lock.
func (l *sessionLock) Release() { l.release() }

// leadership is the connection that holds, or asks for, the lock of the process that leads.
type leadership struct {
	mu     sync.Mutex
	conn   *pgx.Conn
	held   bool
	closed bool
}

// Lead implements work.Store.
func (s *Store) Lead(ctx context.Context) (bool, error) {
	l := &s.leading
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return false, nil
	}
	if l.conn == nil || l.conn.IsClosed() {
		conn, err := s.lockConnection(ctx)
		if err != nil {
			return false, err
		}
		l.conn, l.held = conn, false
	}
	var err error
	if l.held {
		err = l.conn.Ping(ctx)
	} else {
		err = l.conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, int64(leaderLock)).Scan(&l.held)
	}
	if err != nil {
		closeConnection(l.conn)
		l.conn, l.held = nil, false
		return false, err
	}
	return l.held, nil
}

// resign gives the lead up for good.
func (s *Store) resign() {
	l := &s.leading
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.conn != nil {
		closeConnection(l.conn)
	}
	l.conn, l.held, l.closed = nil, false, true
}
