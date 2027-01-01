package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"runtime"
	"time"
)

// The lock on credentials.json (docs/design/sdk-common-behavior.md section 4). Every SDK takes it the
// same way, so the protocol is the exclusive creation of a file: Node.js has no flock.
const (
	lockSuffix = ".lock"
	// lockStale is how long a lock must stay untouched before it is taken over. Its owner touches
	// it every lockStale/5, so only an owner that died leaves it alone for that long.
	lockStale = 10 * time.Second
	// lockWaitTimeout bounds the wait for a live owner; it is longer than one token request.
	lockWaitTimeout = 45 * time.Second
	lockPoll        = 50 * time.Millisecond
)

// retryWhileOpen runs fn again for a moment when it fails on Windows, which refuses to replace or remove
// a file while another process has it open, if only to read it. Elsewhere fn runs once.
func retryWhileOpen(fn func() error) error {
	const patience = 2 * time.Second
	for start := time.Now(); ; time.Sleep(5 * time.Millisecond) {
		err := fn()
		if err == nil || runtime.GOOS != "windows" || errors.Is(err, os.ErrNotExist) || time.Since(start) > patience {
			return err
		}
	}
}

type fileLock struct {
	path  string
	stale time.Duration
}

// lockState is what a waiter compares: a lock that a live owner holds changes its mtime.
type lockState struct {
	owner   string
	touched time.Time
}

// acquire waits until the lock file could be created, and returns the function that removes it.
func (l fileLock) acquire(ctx context.Context) (release func(), err error) {
	owner := rand.Text()
	var seen lockState
	// Measured on this process's own clock from when the lock was last seen to change: the file's
	// mtime may come from another machine, or predate a suspend that also stopped the owner.
	var seenAt time.Time
	for {
		err := createLock(l.path, owner)
		if err == nil {
			return l.hold(owner), nil
		}
		// Windows denies access to the name of a file that is being removed.
		if !errors.Is(err, os.ErrExist) && (runtime.GOOS != "windows" || !errors.Is(err, os.ErrPermission)) {
			return nil, fmt.Errorf("auth: lock credentials file: %w", err)
		}
		if now, ok := readLock(l.path); ok {
			if seenAt.IsZero() || now != seen {
				seen, seenAt = now, time.Now()
			} else if time.Since(seenAt) >= l.stale {
				l.breakStale(seen.owner, owner)
				seenAt = time.Time{}
				continue
			}
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("auth: wait for the lock %q held by another process: %w", l.path, ctx.Err())
		case <-time.After(lockPoll):
		}
	}
}

func createLock(path, owner string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(owner)
	if err := errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func readLock(path string) (lockState, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return lockState{}, false
	}
	owner, err := os.ReadFile(path)
	if err != nil {
		return lockState{}, false
	}
	return lockState{owner: string(owner), touched: info.ModTime()}, true
}

// hold touches the lock until the returned function removes it.
func (l fileLock) hold(owner string) func() {
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		tick := time.NewTicker(l.stale / 5)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-tick.C:
				_ = os.Chtimes(l.path, now, now)
			}
		}
	}()
	return func() {
		close(stop)
		<-stopped
		// Not ours any more if this process was suspended for so long that a waiter took it over.
		if now, ok := readLock(l.path); ok && now.owner == owner {
			_ = retryWhileOpen(func() error { return os.Remove(l.path) })
		}
	}
}

// breakStale removes the lock of staleOwner. Another waiter may have done so already and hold a new
// lock at the same path, so the file is moved aside, looked at, and put back if it is not the stale one.
func (l fileLock) breakStale(staleOwner, self string) {
	aside := l.path + "." + self
	if err := retryWhileOpen(func() error { return os.Rename(l.path, aside) }); err != nil {
		return
	}
	if moved, ok := readLock(aside); ok && moved.owner != staleOwner {
		_ = os.Link(aside, l.path) // fails, rightly, if someone holds the lock by now
	}
	_ = retryWhileOpen(func() error { return os.Remove(aside) })
}
