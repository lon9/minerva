package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	envHelperStore = "MINERVA_TEST_REFRESH_STORE"
	envHelperURL   = "MINERVA_TEST_REFRESH_URL"
)

// rotatingEndpoint is a token endpoint that behaves like Hydra: every refresh rotates the token, and
// presenting a used one revokes the whole login.
type rotatingEndpoint struct {
	mu        sync.Mutex
	current   string
	refreshes int
	revoked   bool
}

func (e *rotatingEndpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	time.Sleep(50 * time.Millisecond) // widen the window in which another process could refresh too
	if e.revoked || r.FormValue("refresh_token") != e.current {
		e.revoked = true
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
		return
	}
	e.refreshes++
	e.current = fmt.Sprintf("refresh-%d", e.refreshes)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": fmt.Sprintf("access-%d", e.refreshes), "refresh_token": e.current, "expires_in": 600})
}

// TestRefreshHelperProcess is not a test: it is the body of the processes started below.
func TestRefreshHelperProcess(t *testing.T) {
	path := os.Getenv(envHelperStore)
	if path == "" {
		t.Skip("helper process of TestResolver_Token_SeparateProcessesRefreshOnce")
	}
	r := &Resolver{Profile: "p", Store: &Store{Path: path}, DeviceFlowTokenURL: os.Getenv(envHelperURL)}
	tok, err := r.Token(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("token=%s\n", tok)
}

func TestResolver_Token_SeparateProcessesRefreshOnce(t *testing.T) {
	// Arrange
	endpoint := &rotatingEndpoint{current: "refresh-0"}
	srv := httptest.NewServer(endpoint)
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "credentials.json")
	if err := (&Store{Path: path}).Save("p", Credentials{RefreshToken: "refresh-0"}); err != nil {
		t.Fatal(err)
	}

	// Act
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const processes = 8
	outputs := make([]string, processes)
	var wg sync.WaitGroup
	for i := range processes {
		wg.Go(func() {
			cmd := exec.Command(self, "-test.run=^TestRefreshHelperProcess$", "-test.v")
			cmd.Env = append(os.Environ(), envHelperStore+"="+path, envHelperURL+"="+srv.URL)
			out, err := cmd.CombinedOutput()
			outputs[i] = fmt.Sprintf("%s(exit: %v)", out, err)
		})
	}
	wg.Wait()

	// Assert
	for i, out := range outputs {
		if !strings.Contains(out, "token=access-1\n") {
			t.Errorf("process %d did not get the refreshed token:\n%s", i, out)
		}
	}
	if endpoint.refreshes != 1 || endpoint.revoked {
		t.Errorf("refreshes = %d, revoked = %v; want 1, false", endpoint.refreshes, endpoint.revoked)
	}
}

func TestStore_Save_ConcurrentWritersKeepEachOthersProfiles(t *testing.T) {
	// Arrange
	path := filepath.Join(t.TempDir(), "credentials.json")

	// Act
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			if err := (&Store{Path: path}).Save(fmt.Sprintf("p%d", i), Credentials{RefreshToken: "r"}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()

	// Assert
	all, err := (&Store{Path: path}).readAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 10 {
		t.Errorf("%d profiles saved, want 10", len(all))
	}
}

func TestStore_Save_LeavesOnlyAPrivateCredentialsFile(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	path := filepath.Join(dir, "credentials.json")
	if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Act
	if err := (&Store{Path: path}).Save("p", Credentials{RefreshToken: "r"}); err != nil {
		t.Fatal(err)
	}

	// Assert
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("left behind: %v", entries)
	}
	// Windows has no permission bits: the user's profile directory is private there.
	if info, _ := os.Stat(path); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %o, want 600", info.Mode().Perm())
	}
}

func TestFileLock_ALockWhoseOwnerDiedIsTakenOver(t *testing.T) {
	// Arrange
	path := filepath.Join(t.TempDir(), "credentials.json")
	if err := os.WriteFile(path+lockSuffix, []byte("dead"), 0o600); err != nil {
		t.Fatal(err)
	}
	l := fileLock{path: path + lockSuffix, stale: 200 * time.Millisecond}

	// Act
	start := time.Now()
	release, err := l.acquire(context.Background())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited < l.stale {
		t.Errorf("taken over after %s, before it was stale", waited)
	}
	release()
	if _, err := os.Stat(l.path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("lock file is still there: %v", err)
	}
}

func TestFileLock_ALiveOwnerIsWaitedForHoweverLongItTakes(t *testing.T) {
	// Arrange
	l := fileLock{path: filepath.Join(t.TempDir(), "lock"), stale: 200 * time.Millisecond}
	release, err := l.acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 5*l.stale)
	defer cancel()

	// Act
	_, err = l.acquire(ctx)

	// Assert
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want context.DeadlineExceeded: a live lock was taken over", err)
	}
}

func TestFileLock_ReleaseLeavesALockThatSomeoneElseTook(t *testing.T) {
	// Arrange
	l := fileLock{path: filepath.Join(t.TempDir(), "lock"), stale: time.Minute}
	release, err := l.acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.path, []byte("someone else"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	release()

	// Assert
	if got, _ := os.ReadFile(l.path); string(got) != "someone else" {
		t.Errorf("lock content = %q; the other owner's lock was removed", got)
	}
}

func TestResolver_Token_DoesNotSpendTheRefreshTokenWhenItCannotLock(t *testing.T) {
	// Arrange: a directory in the place of the lock can neither be created nor taken over.
	endpoint := &rotatingEndpoint{current: "refresh-0"}
	srv := httptest.NewServer(endpoint)
	defer srv.Close()
	store := &Store{Path: filepath.Join(t.TempDir(), "missing-parent", "credentials.json")}
	if err := store.Save("p", Credentials{RefreshToken: "refresh-0"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(store.Path+lockSuffix, 0o700); err != nil {
		t.Fatal(err)
	}
	r := &Resolver{Profile: "p", Store: store, DeviceFlowTokenURL: srv.URL}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	// Act
	_, err := r.Token(ctx)

	// Assert
	if err == nil {
		t.Error("Token succeeded without the lock")
	}
	if endpoint.refreshes != 0 {
		t.Errorf("refreshes = %d, want 0", endpoint.refreshes)
	}
}
