package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lon9/minerva/sdk/go/auth"
)

// expiredSoon is below golang.org/x/oauth2's 10s expiry margin, so a token
// with this lifetime is never reused.
const expiredSoon = 1

func writeToken(w http.ResponseWriter, token string, expiresIn int) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": token, "expires_in": expiresIn})
}

func TestResolver_Token_RenewsServiceAccountTokenAfterFirstContextIsCanceled(t *testing.T) {
	// Arrange
	var requests atomic.Int32
	srv := tokenEndpointStub(t, func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		writeToken(w, "sa-token", expiredSoon)
	})
	r := &auth.Resolver{ServiceAccount: &auth.ServiceAccountConfig{ClientID: "id", ClientSecret: "secret", TokenURL: srv.URL}}
	first, cancel := context.WithCancel(context.Background())
	if _, err := r.Token(first); err != nil {
		t.Fatalf("first Token: %v", err)
	}
	cancel()

	// Act
	_, err := r.Token(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Token after the first context was canceled: %v", err)
	}
	if got := requests.Load(); got != 2 {
		t.Errorf("token requests = %d, want 2", got)
	}
}

func TestResolver_Token_CancelingOneCallerDoesNotFailTheOthersSharingTheRequest(t *testing.T) {
	// Arrange
	arrived := make(chan struct{}, 8)
	release := make(chan struct{})
	srv := tokenEndpointStub(t, func(w http.ResponseWriter, _ *http.Request) {
		arrived <- struct{}{}
		<-release
		writeToken(w, "sa-token", 600)
	})
	r := &auth.Resolver{ServiceAccount: &auth.ServiceAccountConfig{ClientID: "id", ClientSecret: "secret", TokenURL: srv.URL}}
	first, cancel := context.WithCancel(context.Background())
	firstErr := make(chan error, 1)
	go func() {
		_, err := r.Token(first)
		firstErr <- err
	}()
	<-arrived
	secondErr := make(chan error, 1)
	go func() {
		_, err := r.Token(context.Background())
		secondErr <- err
	}()
	time.Sleep(50 * time.Millisecond) // let the second caller join

	// Act
	cancel()
	err := <-firstErr
	close(release)

	// Assert
	if !errors.Is(err, context.Canceled) {
		t.Errorf("first caller error = %v, want context.Canceled", err)
	}
	if err := <-secondErr; err != nil {
		t.Errorf("second caller error = %v, want nil", err)
	}
}

func TestResolver_Token_StuckTokenEndpointReturnsAtTheCallersDeadline(t *testing.T) {
	// Arrange
	release := make(chan struct{})
	srv := tokenEndpointStub(t, func(http.ResponseWriter, *http.Request) { <-release })
	t.Cleanup(func() { close(release) })
	r := &auth.Resolver{ServiceAccount: &auth.ServiceAccountConfig{ClientID: "id", ClientSecret: "secret", TokenURL: srv.URL}}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	// Act
	_, err := r.Token(ctx)

	// Assert
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context.DeadlineExceeded", err)
	}
}
