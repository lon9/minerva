package notification

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/notificationrepo"
)

// DefaultListenerRetryDelay is how long Listener.Run waits before
// re-acquiring a session after one breaks (design doc 6章: a dropped LISTEN
// session only delays real-time delivery, so a short fixed backoff is
// enough - ListNotifications remains the source of truth in the meantime).
const DefaultListenerRetryDelay = 2 * time.Second

// listenSession is what Listener needs from one dedicated Postgres session:
// issue LISTEN once, then block for NOTIFY payloads until the session
// breaks or ctx ends. pgxSession (below) implements it against a real
// *pgxpool.Conn; tests use a fake to drive Listener without Postgres.
type listenSession interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	WaitForNotification(ctx context.Context) (*pgconn.Notification, error)
	Release()
}

// sessionAcquirer acquires one dedicated listenSession. poolAcquirer
// (below) implements it against a *pgxpool.Pool; tests use a fake.
type sessionAcquirer interface {
	Acquire(ctx context.Context) (listenSession, error)
}

// poolAcquirer adapts a *pgxpool.Pool to sessionAcquirer. A LISTEN session
// must be a single, held connection - not a new one per query the way the
// rest of notificationrepo uses the pool - because Postgres NOTIFY delivery
// is per-session (design doc 6章: "notification-adminはPgBouncer等の外部
// プーラーを経由しない...LISTEN専用のセッション接続を確保できる").
type poolAcquirer struct {
	pool *pgxpool.Pool
}

func (p poolAcquirer) Acquire(ctx context.Context) (listenSession, error) {
	conn, err := p.pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	return pgxSession{conn: conn}, nil
}

// pgxSession implements listenSession against one *pgxpool.Conn.
type pgxSession struct {
	conn *pgxpool.Conn
}

func (s pgxSession) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	return s.conn.Exec(ctx, sql, args...)
}

func (s pgxSession) WaitForNotification(ctx context.Context) (*pgconn.Notification, error) {
	return s.conn.Conn().WaitForNotification(ctx)
}

func (s pgxSession) Release() {
	s.conn.Release()
}

// Listener holds one dedicated Postgres LISTEN session per notification-admin
// replica and forwards every notification_events NOTIFY payload (a
// recipient id, or GlobalRecipient for a GLOBAL-scope event) to
// Broker.Publish (design doc 6章).
type Listener struct {
	acquirer   sessionAcquirer
	broker     *Broker
	logger     *slog.Logger
	retryDelay time.Duration
}

// NewListener wires a Listener against pool. broker must not be nil - a
// Listener with nowhere to publish would silently discard every
// notification. logger defaults to slog.Default().
func NewListener(pool *pgxpool.Pool, broker *Broker, logger *slog.Logger) *Listener {
	return newListener(poolAcquirer{pool: pool}, broker, logger, DefaultListenerRetryDelay)
}

func newListener(acquirer sessionAcquirer, broker *Broker, logger *slog.Logger, retryDelay time.Duration) *Listener {
	if logger == nil {
		logger = slog.Default()
	}
	return &Listener{acquirer: acquirer, broker: broker, logger: logger, retryDelay: retryDelay}
}

// Run holds a LISTEN session until ctx is canceled, reconnecting with a
// fixed backoff whenever the session breaks. It returns once ctx is done.
func (l *Listener) Run(ctx context.Context) {
	for ctx.Err() == nil {
		err := l.listenOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			l.logger.ErrorContext(ctx, "notification-admin: LISTEN session failed, retrying", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(l.retryDelay):
		}
	}
}

// listenOnce acquires one session, issues LISTEN, and forwards
// notifications until the session errors or ctx ends.
func (l *Listener) listenOnce(ctx context.Context) error {
	sess, err := l.acquirer.Acquire(ctx)
	if err != nil {
		return err
	}
	defer sess.Release()

	if _, err := sess.Exec(ctx, "LISTEN "+notificationrepo.ListenChannel); err != nil {
		return err
	}
	for {
		n, err := sess.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		l.broker.Publish(n.Payload)
	}
}
