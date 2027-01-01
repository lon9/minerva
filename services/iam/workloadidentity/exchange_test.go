package workloadidentity

import (
	"context"
	"errors"
	"testing"

	"github.com/golang-jwt/jwt/v5"
)

type fakeBindingLookup struct {
	bindings map[string]Binding // key: issuer + "|" + subject
}

func (f *fakeBindingLookup) GetByIssuerSubject(_ context.Context, issuer, subject string) (Binding, error) {
	b, ok := f.bindings[issuer+"|"+subject]
	if !ok {
		return Binding{}, ErrBindingNotFound
	}
	return b, nil
}

type exchangeCall struct{ assertion, serviceAccountID string }

type fakeAssertionExchanger struct {
	calls []exchangeCall
	token AccessToken
	err   error
}

func (f *fakeAssertionExchanger) Exchange(_ context.Context, assertion, serviceAccountID string) (AccessToken, error) {
	f.calls = append(f.calls, exchangeCall{assertion, serviceAccountID})
	return f.token, f.err
}

func newExchangeService(t *testing.T, bindings map[string]Binding, ex *fakeAssertionExchanger) (*ExchangeService, string) {
	t.Helper()
	key := newTestKey(t)
	svc := NewExchangeService(newTestVerifier(key), &fakeBindingLookup{bindings: bindings}, ex)
	return svc, signToken(t, key, jwt.SigningMethodRS256, validClaims())
}

func TestExchange_ReturnsHydraTokenForBoundServiceAccount(t *testing.T) {
	// Arrange
	ex := &fakeAssertionExchanger{token: AccessToken{Value: "hydra-token", ExpiresInSeconds: 600}}
	svc, projected := newExchangeService(t, map[string]Binding{
		testIssuer + "|" + testSubject: {ID: "b1", ServiceAccountID: "sa-1", Issuer: testIssuer, Subject: testSubject, Audience: testAudience},
	}, ex)

	// Act
	got, err := svc.Exchange(context.Background(), projected)

	// Assert
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if got.Value != "hydra-token" || got.ExpiresInSeconds != 600 {
		t.Fatalf("got %+v", got)
	}
	if len(ex.calls) != 1 || ex.calls[0].serviceAccountID != "sa-1" || ex.calls[0].assertion != projected {
		t.Fatalf("exchanger calls = %+v", ex.calls)
	}
}

func TestExchange_UnauthenticatedWhenNoBindingMatches(t *testing.T) {
	// Arrange
	ex := &fakeAssertionExchanger{}
	svc, projected := newExchangeService(t, map[string]Binding{}, ex)

	// Act
	_, err := svc.Exchange(context.Background(), projected)

	// Assert
	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("got %v, want ErrUnauthenticated", err)
	}
	if len(ex.calls) != 0 {
		t.Fatal("must not call Hydra without a binding")
	}
}

func TestExchange_UnauthenticatedWhenTokenInvalid(t *testing.T) {
	// Arrange
	ex := &fakeAssertionExchanger{}
	svc, _ := newExchangeService(t, map[string]Binding{
		testIssuer + "|" + testSubject: {ServiceAccountID: "sa-1", Audience: testAudience},
	}, ex)

	// Act
	_, err := svc.Exchange(context.Background(), "garbage")

	// Assert
	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("got %v, want ErrUnauthenticated", err)
	}
	if len(ex.calls) != 0 {
		t.Fatal("must not call Hydra for an invalid token")
	}
}

func TestExchange_UnauthenticatedWhenBindingAudienceNotInToken(t *testing.T) {
	// Arrange
	ex := &fakeAssertionExchanger{}
	svc, projected := newExchangeService(t, map[string]Binding{
		testIssuer + "|" + testSubject: {ServiceAccountID: "sa-1", Audience: "a-different-audience"},
	}, ex)

	// Act
	_, err := svc.Exchange(context.Background(), projected)

	// Assert
	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("got %v, want ErrUnauthenticated", err)
	}
	if len(ex.calls) != 0 {
		t.Fatal("must not call Hydra when the binding audience does not match")
	}
}

func TestExchange_PropagatesExchangerFailureAsNonAuthError(t *testing.T) {
	// Arrange
	boom := errors.New("hydra down")
	ex := &fakeAssertionExchanger{err: boom}
	svc, projected := newExchangeService(t, map[string]Binding{
		testIssuer + "|" + testSubject: {ServiceAccountID: "sa-1", Audience: testAudience},
	}, ex)

	// Act
	_, err := svc.Exchange(context.Background(), projected)

	// Assert
	if !errors.Is(err, boom) {
		t.Fatalf("got %v, want wrapped hydra error", err)
	}
	if errors.Is(err, ErrUnauthenticated) {
		t.Fatal("an upstream outage must not read as an authentication failure")
	}
}
