package hydralogin_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/lon9/minerva/db/repo"
)

type fakeTokenHookUsers struct {
	user repo.User
	err  error
}

func (f *fakeTokenHookUsers) GetByID(context.Context, string) (repo.User, error) {
	return f.user, f.err
}

func TestTokenHookHandler_ServeHTTP_deactivatedUserIsRefusedOnEveryGrant(t *testing.T) {
	deactivatedAt := time.Now()
	for _, grant := range []string{"authorization_code", "refresh_token", "urn:ietf:params:oauth:grant-type:device_code"} {
		t.Run(grant, func(t *testing.T) {
			// Arrange
			h := newTokenHookHandler(&fakeHydraTokenHookAccounts{})
			h.Users = &fakeTokenHookUsers{user: repo.User{ID: "user-1", DeactivatedAt: &deactivatedAt}}

			// Act
			rec := serveTokenHook(t, h, tokenHookRequestBody(t, "user-1", "web-client", []string{grant}))

			// Assert
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403, body=%s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestTokenHookHandler_ServeHTTP_activeAndUnknownUsersStillGetATokenAndAnUnreadableStatusFailsClosed(t *testing.T) {
	tests := []struct {
		name string
		user *fakeTokenHookUsers
		want int
	}{
		{"active user", &fakeTokenHookUsers{user: repo.User{ID: "user-1"}}, http.StatusOK},
		{"user without a row keeps the existing behaviour", &fakeTokenHookUsers{err: repo.ErrNotFound}, http.StatusOK},
		{"unreadable status fails closed", &fakeTokenHookUsers{err: errors.New("postgres down")}, http.StatusForbidden},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newTokenHookHandler(&fakeHydraTokenHookAccounts{})
			h.Users = tc.user
			rec := serveTokenHook(t, h, tokenHookRequestBody(t, "user-1", "web-client", []string{"refresh_token"}))
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
		})
	}
}
