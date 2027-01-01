package workloadidentity

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeExchanger struct {
	token AccessToken
	err   error
	got   string
}

func (f *fakeExchanger) Exchange(_ context.Context, projectedToken string) (AccessToken, error) {
	f.got = projectedToken
	return f.token, f.err
}

func exchangeRequest(token string) *iamv1.ExchangeWorkloadIdentityTokenRequest {
	return &iamv1.ExchangeWorkloadIdentityTokenRequest{ProjectedToken: token}
}

func TestConnectServer_ExchangeWorkloadIdentityToken(t *testing.T) {
	t.Run("returns the access token and its lifetime on success", func(t *testing.T) {
		// Arrange
		ex := &fakeExchanger{token: AccessToken{Value: "hydra-token", ExpiresInSeconds: 900}}
		srv := NewConnectServer(ex)

		// Act
		resp, err := srv.ExchangeWorkloadIdentityToken(connecttest.WithRequest(t, context.Background(), exchangeRequest("projected")))

		// Assert
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.GetAccessToken() != "hydra-token" || resp.GetExpiresInSeconds() != 900 {
			t.Errorf("got %+v", resp)
		}
		if ex.got != "projected" {
			t.Errorf("exchanger got %q, want the projected token", ex.got)
		}
	})

	t.Run("rejects an empty projected token as invalid argument without calling the exchanger", func(t *testing.T) {
		ex := &fakeExchanger{}
		srv := NewConnectServer(ex)

		_, err := srv.ExchangeWorkloadIdentityToken(connecttest.WithRequest(t, context.Background(), exchangeRequest("")))

		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("code = %v, want InvalidArgument", connect.CodeOf(err))
		}
		if ex.got != "" {
			t.Error("exchanger must not be called for an empty token")
		}
	})

	t.Run("maps an unauthenticated failure to Unauthenticated with a generic message", func(t *testing.T) {
		ex := &fakeExchanger{err: errors.Join(ErrUnauthenticated, errors.New("no binding for sub X"))}
		srv := NewConnectServer(ex)

		_, err := srv.ExchangeWorkloadIdentityToken(connecttest.WithRequest(t, context.Background(), exchangeRequest("projected")))

		if connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Fatalf("code = %v, want Unauthenticated", connect.CodeOf(err))
		}
		var ce *connect.Error
		errors.As(err, &ce)
		if ce.Message() != "unauthenticated" {
			t.Errorf("message %q leaks detail; want generic", ce.Message())
		}
	})

	t.Run("maps an upstream failure to Unavailable, distinct from unauthenticated", func(t *testing.T) {
		ex := &fakeExchanger{err: errors.New("hydra down")}
		srv := NewConnectServer(ex)

		_, err := srv.ExchangeWorkloadIdentityToken(connecttest.WithRequest(t, context.Background(), exchangeRequest("projected")))

		if connect.CodeOf(err) != connect.CodeUnavailable {
			t.Errorf("code = %v, want Unavailable", connect.CodeOf(err))
		}
	})
}
