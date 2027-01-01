package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const workloadExchangePath = "/paas.iam.v1.IamWorkloadIdentityService/ExchangeWorkloadIdentityToken"

func writeProjectedToken(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func rotateProjectedToken(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// workloadExchangeServer answers ExchangeWorkloadIdentityToken with accessToken and
// counts the calls it receives.
func workloadExchangeServer(t *testing.T, accessToken string, expiresIn string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != workloadExchangePath {
			http.NotFound(w, r)
			return
		}
		var body struct {
			ProjectedToken string `json:"projectedToken"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if !strings.HasPrefix(body.ProjectedToken, "projected-jwt") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":"unauthenticated","message":"invalid token"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"accessToken":"` + accessToken + `","expiresInSeconds":"` + expiresIn + `"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestToken_ExchangesProjectedTokenForAccessToken(t *testing.T) {
	// Arrange
	srv, _ := workloadExchangeServer(t, "access-1", "3600")
	wi := NewWorkloadIdentity(srv.URL, writeProjectedToken(t, "projected-jwt\n"))

	// Act
	got, err := wi.Token(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Token() error = %v", err)
	}
	if got != "access-1" {
		t.Errorf("Token() = %q, want access-1", got)
	}
}

func TestToken_ReusesCachedTokenUntilNearExpiry(t *testing.T) {
	// Arrange
	srv, calls := workloadExchangeServer(t, "access-1", "3600")
	path := writeProjectedToken(t, "projected-jwt")
	wi := NewWorkloadIdentity(srv.URL, path)
	now := time.Date(2026, 10, 17, 0, 0, 0, 0, time.UTC)
	wi.now = func() time.Time { return now }

	// Act
	_, _ = wi.Token(context.Background())
	now = now.Add(30 * time.Minute)
	_, _ = wi.Token(context.Background())
	afterFirst := calls.Load()
	now = now.Add(30 * time.Minute) // inside the refresh margin of the 1h token
	rotateProjectedToken(t, path, "projected-jwt-2")
	_, _ = wi.Token(context.Background())

	// Assert
	if afterFirst != 1 {
		t.Errorf("exchange calls before expiry margin = %d, want 1", afterFirst)
	}
	if calls.Load() != 2 {
		t.Errorf("exchange calls after expiry margin = %d, want 2", calls.Load())
	}
}

func TestToken_ReturnsErrorWhenExchangeIsRejected(t *testing.T) {
	// Arrange
	srv, _ := workloadExchangeServer(t, "access-1", "3600")
	wi := NewWorkloadIdentity(srv.URL, writeProjectedToken(t, "other-jwt"))

	// Act
	_, err := wi.Token(context.Background())

	// Assert
	if err == nil || !strings.Contains(err.Error(), "unauthenticated") {
		t.Fatalf("Token() error = %v, want it to mention unauthenticated", err)
	}
}

func TestToken_ReturnsErrorWhenTokenFileIsMissing(t *testing.T) {
	// Arrange
	srv, _ := workloadExchangeServer(t, "access-1", "3600")
	wi := NewWorkloadIdentity(srv.URL, filepath.Join(t.TempDir(), "absent"))

	// Act
	_, err := wi.Token(context.Background())

	// Assert
	if err == nil {
		t.Fatal("Token() error = nil, want an error for the missing token file")
	}
}

func TestToken_ServesConcurrentCallersFromOneExchange(t *testing.T) {
	// Arrange
	srv, calls := workloadExchangeServer(t, "access-1", "3600")
	wi := NewWorkloadIdentity(srv.URL, writeProjectedToken(t, "projected-jwt"))

	// Act
	done := make(chan struct{})
	for range 8 {
		go func() {
			_, _ = wi.Token(context.Background())
			done <- struct{}{}
		}()
	}
	for range 8 {
		<-done
	}

	// Assert: Hydra accepts a projected token's jti only once, so one exchange must serve all callers.
	if calls.Load() != 1 {
		t.Errorf("exchange calls = %d, want 1", calls.Load())
	}
}

// newRotationFixture returns a client whose first exchange (projected-jwt, 10m
// access token) already happened at the returned clock, which tests advance.
func newRotationFixture(t *testing.T) (wi *WorkloadIdentity, calls *atomic.Int32, path string, now *time.Time) {
	t.Helper()
	srv, calls := workloadExchangeServer(t, "access-1", "600")
	path = writeProjectedToken(t, "projected-jwt")
	wi = NewWorkloadIdentity(srv.URL, path)
	clock := time.Date(2026, 10, 17, 0, 0, 0, 0, time.UTC)
	wi.now = func() time.Time { return clock }
	if _, err := wi.Token(context.Background()); err != nil {
		t.Fatalf("first Token() error = %v", err)
	}
	return wi, calls, path, &clock
}

func TestToken_KeepsCachedTokenWhenProjectedTokenIsNotYetRotated(t *testing.T) {
	// Arrange: the access token (10m) is shorter than the projected token's
	// rotation, so a refresh can find the same, already-spent projected token.
	wi, calls, _, now := newRotationFixture(t)
	*now = now.Add(9*time.Minute + 30*time.Second) // inside the refresh margin, not yet expired

	// Act
	got, err := wi.Token(context.Background())

	// Assert
	if err != nil || got != "access-1" {
		t.Fatalf("Token() = %q, %v, want the cached access-1", got, err)
	}
	if calls.Load() != 1 {
		t.Errorf("exchange calls = %d, want 1: a spent projected token must not be sent again", calls.Load())
	}
}

func TestToken_ReportsUnrotatedProjectedTokenOnceTheCachedTokenExpired(t *testing.T) {
	// Arrange
	wi, calls, _, now := newRotationFixture(t)
	*now = now.Add(11 * time.Minute)

	// Act
	_, err := wi.Token(context.Background())

	// Assert
	if !errors.Is(err, ErrProjectedTokenNotRotated) {
		t.Fatalf("Token() error = %v, want ErrProjectedTokenNotRotated", err)
	}
	if calls.Load() != 1 {
		t.Errorf("exchange calls = %d, want 1", calls.Load())
	}
}

func TestToken_ExchangesAgainOnceTheProjectedTokenIsRotated(t *testing.T) {
	// Arrange
	wi, calls, path, now := newRotationFixture(t)
	*now = now.Add(11 * time.Minute)
	if _, err := wi.Token(context.Background()); !errors.Is(err, ErrProjectedTokenNotRotated) {
		t.Fatalf("setup: Token() error = %v", err)
	}

	// Act
	rotateProjectedToken(t, path, "projected-jwt-rotated")
	_, err := wi.Token(context.Background())

	// Assert
	if err != nil || calls.Load() != 2 {
		t.Errorf("Token() error = %v, calls = %d, want a second exchange", err, calls.Load())
	}
}

func TestToken_ServesCachedTokenAndBacksOffWhenARefreshFails(t *testing.T) {
	// Arrange
	wi, calls, path, now := newRotationFixture(t)
	rotateProjectedToken(t, path, "other-jwt") // the server rejects it
	*now = now.Add(9*time.Minute + 30*time.Second)

	// Act
	first, firstErr := wi.Token(context.Background())
	second, secondErr := wi.Token(context.Background())

	// Assert
	if firstErr != nil || secondErr != nil || first != "access-1" || second != "access-1" {
		t.Fatalf("Token() = %q, %v then %q, %v, want the cached token both times", first, firstErr, second, secondErr)
	}
	if calls.Load() != 2 {
		t.Errorf("exchange calls = %d, want 2: one failed refresh, then a back-off", calls.Load())
	}

	// Act: after the back-off the refresh is tried again
	*now = now.Add(workloadRetryInterval)
	_, _ = wi.Token(context.Background())
	if calls.Load() != 3 {
		t.Errorf("exchange calls after back-off = %d, want 3", calls.Load())
	}
}
