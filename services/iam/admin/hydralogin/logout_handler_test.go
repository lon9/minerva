package hydralogin_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

func TestLogoutHandler_ServeHTTP_missingLogoutChallengeReturns400(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{}
	h := &hydralogin.LogoutHandler{Hydra: hydra}
	req := httptest.NewRequest(http.MethodGet, "/iam/logout", nil)
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if hydra.gotLogoutChallenge != "" {
		t.Fatalf("Hydra.GetLogoutRequest called with %q, want no call", hydra.gotLogoutChallenge)
	}
}

func TestLogoutHandler_ServeHTTP_invalidLogoutChallengeReturns400(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{logoutErr: errors.New("challenge not found")}
	h := &hydralogin.LogoutHandler{Hydra: hydra}
	req := httptest.NewRequest(http.MethodGet, "/iam/logout?logout_challenge=bad-challenge", nil)
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if hydra.gotLogoutChallenge != "bad-challenge" {
		t.Fatalf("Hydra.GetLogoutRequest challenge = %q, want %q", hydra.gotLogoutChallenge, "bad-challenge")
	}
	if hydra.gotLogoutAcceptChallenge != "" {
		t.Fatalf("Hydra.AcceptLogoutRequest called with challenge %q, want no call", hydra.gotLogoutAcceptChallenge)
	}
}

func TestLogoutHandler_ServeHTTP_hydraAcceptFailureReturns502(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{logoutAcceptErr: errors.New("hydra unreachable")}
	h := &hydralogin.LogoutHandler{Hydra: hydra}
	req := httptest.NewRequest(http.MethodGet, "/iam/logout?logout_challenge=logout-challenge-123", nil)
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
	if hydra.gotLogoutAcceptChallenge != "logout-challenge-123" {
		t.Fatalf("Hydra.AcceptLogoutRequest challenge = %q, want %q", hydra.gotLogoutAcceptChallenge, "logout-challenge-123")
	}
}

func TestLogoutHandler_ServeHTTP_successAcceptsAndRedirects(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{
		logoutAcceptRedirectTo: "https://minerva.example/oauth2/sessions/logout?resume=1",
	}
	h := &hydralogin.LogoutHandler{Hydra: hydra}
	req := httptest.NewRequest(http.MethodGet, "/iam/logout?logout_challenge=logout-challenge-123", nil)
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if got := rec.Header().Get("Location"); got != "https://minerva.example/oauth2/sessions/logout?resume=1" {
		t.Fatalf("Location = %q, want %q", got, "https://minerva.example/oauth2/sessions/logout?resume=1")
	}
	if hydra.gotLogoutChallenge != "logout-challenge-123" {
		t.Fatalf("Hydra.GetLogoutRequest challenge = %q, want %q", hydra.gotLogoutChallenge, "logout-challenge-123")
	}
	if hydra.gotLogoutAcceptChallenge != "logout-challenge-123" {
		t.Fatalf("Hydra.AcceptLogoutRequest challenge = %q, want %q", hydra.gotLogoutAcceptChallenge, "logout-challenge-123")
	}
}
