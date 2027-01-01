package hydralogin_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

func TestCallbackHandler_ServeHTTP_deactivatedUserIsRefusedWithoutAcceptingTheLogin(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "alice@example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	deactivatedAt := time.Now()
	h := &hydralogin.CallbackHandler{
		Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users,
		UserStatus: &fakeTokenHookUsers{user: repo.User{ID: "user-1", DeactivatedAt: &deactivatedAt}},
	}
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, callbackRequest("auth-code-abc"))

	// Assert
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if hydra.gotAcceptSubject != "" {
		t.Fatalf("AcceptLoginRequest called for subject %q, want no call", hydra.gotAcceptSubject)
	}
}
