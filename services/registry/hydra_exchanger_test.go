package registry

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

const testAudience = "minerva-gateway"

func newFakeHydra(t *testing.T, status int, body string, seen *http.Request) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			*seen = *r
			_ = r.ParseForm()
			seen.Form = r.PostForm
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestHydraExchangerReturnsAccessTokenFromClientCredentialsGrant(t *testing.T) {
	// Arrange
	var seen http.Request
	srv := newFakeHydra(t, http.StatusOK, `{"access_token":"minerva-tok","token_type":"bearer","expires_in":3600}`, &seen)
	ex := NewHydraExchanger(srv.URL, testAudience, srv.Client())

	// Act
	got, err := ex.Exchange(context.Background(), "client-1", "s3cret")

	// Assert
	if err != nil || got != "minerva-tok" {
		t.Fatalf("Exchange = (%q, %v), want (minerva-tok, nil)", got, err)
	}
	if seen.Method != http.MethodPost || seen.Form.Get("grant_type") != "client_credentials" {
		t.Fatalf("request = %s grant_type=%q", seen.Method, seen.Form.Get("grant_type"))
	}
	if u, p, ok := seen.BasicAuth(); !ok || u != "client-1" || p != "s3cret" {
		t.Fatalf("basic auth = (%q, %q, %v)", u, p, ok)
	}
	// Without an audience Hydra mints a token with no aud claim, which the
	// registry's own verifier then refuses (found by the real-Hydra e2e).
	if got := seen.Form.Get("audience"); got != testAudience {
		t.Fatalf("audience = %q, want %q", got, testAudience)
	}
}

func TestHydraExchangerMapsInvalidClientToErrInvalidCredentials(t *testing.T) {
	// Arrange
	srv := newFakeHydra(t, http.StatusUnauthorized, `{"error":"invalid_client","error_description":"bad secret"}`, nil)
	ex := NewHydraExchanger(srv.URL, testAudience, srv.Client())

	// Act
	_, err := ex.Exchange(context.Background(), "client-1", "wrong")

	// Assert
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("err = %v, want ErrInvalidCredentials", err)
	}
}

func TestHydraExchangerTreatsServerErrorAndUnreachableAsOutage(t *testing.T) {
	// Arrange
	down := newFakeHydra(t, http.StatusInternalServerError, `{"error":"server_error"}`, nil)
	unreachable := httptest.NewServer(http.NotFoundHandler())
	unreachableURL := unreachable.URL
	unreachable.Close()

	for name, url := range map[string]string{"5xx": down.URL, "unreachable": unreachableURL} {
		t.Run(name, func(t *testing.T) {
			// Act
			_, err := NewHydraExchanger(url, testAudience, nil).Exchange(context.Background(), "client-1", "s3cret")

			// Assert
			if err == nil || errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("err = %v, want a non-credential error", err)
			}
		})
	}
}

func TestHydraExchangerMapsEveryClientErrorToInvalidCredentials(t *testing.T) {
	// Arrange: 400s such as unauthorized_client must not surface as outages, or
	// an unauthenticated caller could tell client states apart and flood 503s.
	for _, code := range []string{"unauthorized_client", "invalid_request", "invalid_grant", "invalid_scope"} {
		t.Run(code, func(t *testing.T) {
			srv := newFakeHydra(t, http.StatusBadRequest, `{"error":"`+code+`"}`, nil)

			// Act
			_, err := NewHydraExchanger(srv.URL, testAudience, srv.Client()).Exchange(context.Background(), "client-1", "s3cret")

			// Assert
			if !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("err = %v, want ErrInvalidCredentials", err)
			}
		})
	}
}
