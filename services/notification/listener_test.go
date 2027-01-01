package notification

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/lon9/minerva/db/notificationrepo"
)

// fakeListenSession is a scripted listenSession double: it yields whatever
// notifications are pushed onto its channel, then reports waitErr (default
// a benign "session closed") once the test is done with it.
type fakeListenSession struct {
	mu        sync.Mutex
	execCalls []string
	execErr   error
	notify    chan *pgconn.Notification
	released  bool
}

func newFakeListenSession() *fakeListenSession {
	return &fakeListenSession{notify: make(chan *pgconn.Notification, 4)}
}

func (f *fakeListenSession) Exec(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.execCalls = append(f.execCalls, sql)
	return pgconn.CommandTag{}, f.execErr
}

func (f *fakeListenSession) WaitForNotification(ctx context.Context) (*pgconn.Notification, error) {
	select {
	case n, ok := <-f.notify:
		if !ok {
			return nil, errBrokenSession
		}
		return n, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (f *fakeListenSession) Release() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.released = true
}

var errBrokenSession = errors.New("fake: session broken")

// fakeAcquirer hands out sessions from a fixed queue, one per Acquire call.
type fakeAcquirer struct {
	mu       sync.Mutex
	sessions []*fakeListenSession
	acquired int
}

func (f *fakeAcquirer) Acquire(context.Context) (listenSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.acquired >= len(f.sessions) {
		return nil, errors.New("fake: no more sessions")
	}
	s := f.sessions[f.acquired]
	f.acquired++
	return s, nil
}

func TestListener_RunIssuesListenOnTheChannelBeforeWaiting(t *testing.T) {
	// Arrange
	sess := newFakeListenSession()
	acquirer := &fakeAcquirer{sessions: []*fakeListenSession{sess}}
	l := newListener(acquirer, NewBroker(), nil, time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())

	// Act
	go l.Run(ctx)
	waitForCondition(t, func() bool {
		sess.mu.Lock()
		defer sess.mu.Unlock()
		return len(sess.execCalls) == 1
	})
	cancel()

	// Assert
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if len(sess.execCalls) != 1 || sess.execCalls[0] != "LISTEN "+notificationrepo.ListenChannel {
		t.Fatalf("exec calls = %v, want [LISTEN %s]", sess.execCalls, notificationrepo.ListenChannel)
	}
}

func TestListener_RunForwardsNotificationPayloadsToTheBroker(t *testing.T) {
	// Arrange
	sess := newFakeListenSession()
	acquirer := &fakeAcquirer{sessions: []*fakeListenSession{sess}}
	broker := NewBroker()
	wake, unsub := broker.Subscribe("user-1")
	defer unsub()
	l := newListener(acquirer, broker, nil, time.Millisecond)
	ctx := t.Context()

	// Act
	go l.Run(ctx)
	sess.notify <- &pgconn.Notification{Channel: notificationrepo.ListenChannel, Payload: "user-1"}

	// Assert
	assertWoken(t, wake)
}

func TestListener_RunReconnectsAfterASessionError(t *testing.T) {
	// Arrange: the first session breaks immediately; Run must acquire a
	// second one rather than giving up (design doc 6章: a dropped LISTEN
	// session only delays delivery, it must not stop the process).
	first := newFakeListenSession()
	close(first.notify) // WaitForNotification returns errBrokenSession right away
	second := newFakeListenSession()
	acquirer := &fakeAcquirer{sessions: []*fakeListenSession{first, second}}
	l := newListener(acquirer, NewBroker(), nil, time.Millisecond)
	ctx := t.Context()

	// Act
	go l.Run(ctx)

	// Assert
	waitForCondition(t, func() bool {
		acquirer.mu.Lock()
		defer acquirer.mu.Unlock()
		return acquirer.acquired >= 2
	})
	first.mu.Lock()
	if !first.released {
		t.Fatal("first session was never released")
	}
	first.mu.Unlock()
}

func TestListener_RunStopsPromptlyWhenContextIsCanceled(t *testing.T) {
	// Arrange
	sess := newFakeListenSession()
	acquirer := &fakeAcquirer{sessions: []*fakeListenSession{sess}}
	l := newListener(acquirer, NewBroker(), nil, time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	// Act
	go func() {
		l.Run(ctx)
		close(done)
	}()
	waitForCondition(t, func() bool {
		sess.mu.Lock()
		defer sess.mu.Unlock()
		return len(sess.execCalls) == 1
	})
	cancel()

	// Assert
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not stop after ctx was canceled")
	}
}

func waitForCondition(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("condition not met within 1s")
}
