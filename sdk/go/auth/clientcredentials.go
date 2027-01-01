package auth

import (
	"context"
	"net/url"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

// ServiceAccountConfig identifies a ServiceAccount's Hydra OAuth2 client
// credentials (design doc 4 章; iam-service-design.md 3 章's existing
// Client Credentials policy for ServiceAccounts - CreateServiceAccount
// returns exactly these two values).
type ServiceAccountConfig struct {
	ClientID     string
	ClientSecret string
	TokenURL     string
	Scopes       []string
	// Audience is the token's aud; empty means GatewayAudience.
	Audience string
}

// GatewayAudience is the audience the minerva gateway requires of every
// access token. Hydra only puts it in aud when the token request asks for it,
// so a Client Credentials request without it yields a token the gateway
// answers 401 to on every API.
const GatewayAudience = "minerva-gateway"

// clientCredentialsConfig builds the Client Credentials request for cfg,
// asking for the gateway audience unless cfg names another one.
func clientCredentialsConfig(cfg ServiceAccountConfig) *clientcredentials.Config {
	audience := cfg.Audience
	if audience == "" {
		audience = GatewayAudience
	}
	return &clientcredentials.Config{
		ClientID:       cfg.ClientID,
		ClientSecret:   cfg.ClientSecret,
		TokenURL:       cfg.TokenURL,
		Scopes:         cfg.Scopes,
		EndpointParams: url.Values{"audience": {audience}},
	}
}

// GetServiceAccountToken exchanges a ServiceAccount's client_id/
// client_secret for an access token via the Client Credentials grant
// (design doc 4.1 章 resolution priority #1/#2's ServiceAccount path).
func GetServiceAccountToken(ctx context.Context, cfg ServiceAccountConfig) (*oauth2.Token, error) {
	return clientCredentialsConfig(cfg).Token(ctx)
}
