package registry

import (
	"context"
	"errors"

	"github.com/lon9/minerva/pkg/tokenverify"
)

// MinervaTokenUsername is the fixed Basic username under which the password is
// a Minerva access token (Device flow / Workload Identity exchange; design 4章).
// Any other username is a ServiceAccount client_id.
const MinervaTokenUsername = "minerva-token"

// ErrInvalidCredentials reports credentials that were checked and refused.
// Anything else an Authenticator returns is an infrastructure failure.
var ErrInvalidCredentials = errors.New("registry: invalid credentials")

// AccessTokenVerifier verifies a Minerva access token (*tokenverify.Verifier).
type AccessTokenVerifier interface {
	VerifyIdentity(token string) (tokenverify.Identity, error)
}

// ClientCredentialsExchanger runs the OAuth2 client_credentials grant against
// Hydra for a ServiceAccount and returns the resulting Minerva access token.
// It returns ErrInvalidCredentials when Hydra refuses the client.
type ClientCredentialsExchanger interface {
	Exchange(ctx context.Context, clientID, clientSecret string) (accessToken string, err error)
}

// Authenticator resolves docker Basic credentials to a verified identity.
type Authenticator struct {
	verifier  AccessTokenVerifier
	exchanger ClientCredentialsExchanger
}

// NewAuthenticator wires an Authenticator.
func NewAuthenticator(verifier AccessTokenVerifier, exchanger ClientCredentialsExchanger) *Authenticator {
	return &Authenticator{verifier: verifier, exchanger: exchanger}
}

// Authenticate accepts either a Minerva access token (username
// MinervaTokenUsername) or ServiceAccount client credentials. Both end in a
// token verified by the same verifier as every other service uses.
func (a *Authenticator) Authenticate(ctx context.Context, username, password string) (tokenverify.Identity, error) {
	if username == "" || password == "" {
		return tokenverify.Identity{}, ErrInvalidCredentials
	}
	accessToken := password
	if username != MinervaTokenUsername {
		var err error
		if accessToken, err = a.exchanger.Exchange(ctx, username, password); err != nil {
			return tokenverify.Identity{}, err
		}
	}
	identity, err := a.verifier.VerifyIdentity(accessToken)
	if err != nil {
		return tokenverify.Identity{}, ErrInvalidCredentials
	}
	return identity, nil
}
