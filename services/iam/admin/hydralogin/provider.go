package hydralogin

import (
	"context"
	"errors"
)

// Provider is one login identity provider (ADR-0120): it builds the URL
// principals are sent to and completes the flow when the IdP redirects back.
// Implementations: OIDCProvider (any OpenID Connect issuer) and GitHubProvider.
type Provider interface {
	// AuthCodeURL returns the IdP's authorization URL for req.
	AuthCodeURL(ctx context.Context, req AuthRequest) (string, error)

	// Exchange trades the authorization code for the verified identity.
	Exchange(ctx context.Context, code string, v ExchangeParams) (Identity, error)
}

// AuthRequest carries the per-login values bound into the authorization
// request: state (CSRF), nonce (ID token replay) and the PKCE challenge.
type AuthRequest struct {
	State         string
	Nonce         string
	CodeChallenge string // PKCE S256 challenge
}

// ExchangeParams are the secrets held back from the front channel that the
// code exchange must present again.
type ExchangeParams struct {
	Nonce        string
	CodeVerifier string
}

// Identity is the verified identity an IdP returned.
type Identity struct {
	// Subject is the IdP's stable, unique account id (OIDC `sub`, GitHub's
	// numeric user id). Account resolution keys on it, never on Email
	// (ADR-0120 Risks).
	Subject string
	// Email is display-only plus the BOOTSTRAP_OPERATOR_EMAIL match.
	Email string
	// EmailVerified reports whether the IdP asserts ownership of Email. An
	// unverified email never triggers Operator bootstrap.
	EmailVerified bool
}

// ProviderInfo is the public, secret-free description of an enabled provider
// shown on the login screen.
type ProviderInfo struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	DisplayName string `json:"display_name"`
}

// ProviderRegistry resolves enabled login providers by id.
type ProviderRegistry interface {
	// Provider returns the enabled provider with id, or ErrProviderNotFound.
	Provider(ctx context.Context, id string) (Provider, error)
	// Enabled lists enabled providers ordered by id.
	Enabled(ctx context.Context) ([]ProviderInfo, error)
}

// ErrProviderNotFound is returned for an unknown or disabled provider id.
var ErrProviderNotFound = errors.New("hydralogin: login provider not found or disabled")
