package registry

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/tokenverify"
)

type fakeVerifier struct {
	identities map[string]tokenverify.Identity
}

func (f fakeVerifier) VerifyIdentity(token string) (tokenverify.Identity, error) {
	if id, ok := f.identities[token]; ok {
		return id, nil
	}
	return tokenverify.Identity{}, errors.New("bad token")
}

type fakeExchanger struct {
	secrets map[string]string // client_id -> secret
	tokens  map[string]string // client_id -> access token minted on success
	err     error
}

func (f fakeExchanger) Exchange(_ context.Context, clientID, secret string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	if want, ok := f.secrets[clientID]; !ok || want != secret {
		return "", ErrInvalidCredentials
	}
	return f.tokens[clientID], nil
}

func TestAuthenticatorAcceptsMinervaAccessTokenAsPassword(t *testing.T) {
	// Arrange
	want := tokenverify.Identity{Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: "user-1"}, ClientID: "cli"}
	a := NewAuthenticator(fakeVerifier{identities: map[string]tokenverify.Identity{"tok": want}}, fakeExchanger{})

	// Act
	got, err := a.Authenticate(context.Background(), MinervaTokenUsername, "tok")

	// Assert
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Authenticate = (%+v, %v), want (%+v, nil)", got, err, want)
	}
}

func TestAuthenticatorRejectsInvalidMinervaAccessToken(t *testing.T) {
	// Arrange
	a := NewAuthenticator(fakeVerifier{}, fakeExchanger{})

	// Act
	_, err := a.Authenticate(context.Background(), MinervaTokenUsername, "forged")

	// Assert
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("err = %v, want ErrInvalidCredentials", err)
	}
}

func TestAuthenticatorExchangesServiceAccountClientCredentials(t *testing.T) {
	// Arrange: the client_credentials grant yields a Minerva access token, so
	// both credential kinds end in the same verified Identity.
	want := tokenverify.Identity{Principal: rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-1"}}
	a := NewAuthenticator(
		fakeVerifier{identities: map[string]tokenverify.Identity{"sa-token": want}},
		fakeExchanger{secrets: map[string]string{"client-1": "s3cret"}, tokens: map[string]string{"client-1": "sa-token"}},
	)

	// Act
	got, err := a.Authenticate(context.Background(), "client-1", "s3cret")

	// Assert
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Authenticate = (%+v, %v), want (%+v, nil)", got, err, want)
	}
}

func TestAuthenticatorRejectsWrongClientSecretAndEmptyCredentials(t *testing.T) {
	tests := []struct{ name, user, pass string }{
		{"wrong secret", "client-1", "nope"},
		{"unknown client", "ghost", "x"},
		{"empty username", "", "x"},
		{"empty password", "client-1", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			a := NewAuthenticator(fakeVerifier{}, fakeExchanger{secrets: map[string]string{"client-1": "s3cret"}})

			// Act
			_, err := a.Authenticate(context.Background(), tt.user, tt.pass)

			// Assert
			if !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("err = %v, want ErrInvalidCredentials", err)
			}
		})
	}
}

func TestAuthenticatorSurfacesExchangerOutageAsNonCredentialError(t *testing.T) {
	// Arrange: a Hydra outage must not read as "wrong password" (that would
	// make clients retry with the same secret and log a false auth failure).
	outage := errors.New("hydra down")
	a := NewAuthenticator(fakeVerifier{}, fakeExchanger{err: outage})

	// Act
	_, err := a.Authenticate(context.Background(), "client-1", "s3cret")

	// Assert
	if errors.Is(err, ErrInvalidCredentials) || !errors.Is(err, outage) {
		t.Fatalf("err = %v, want the outage, not ErrInvalidCredentials", err)
	}
}
