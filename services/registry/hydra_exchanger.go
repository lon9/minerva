package registry

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

// HydraExchanger is the ClientCredentialsExchanger backed by Hydra's public
// token endpoint. The access token Hydra returns is minted through IAM's token
// hook, so it carries the ServiceAccount's principal claims like any other.
type HydraExchanger struct {
	tokenURL string
	audience string
	client   *http.Client
}

var _ ClientCredentialsExchanger = (*HydraExchanger)(nil)

// NewHydraExchanger targets the Hydra public URL (e.g. https://hydra:4444).
// audience is requested explicitly: Hydra leaves the aud claim empty when none
// is asked for, and the verifier that checks the token requires one. It must be
// the gateway audience the verifier is configured with. client may be nil for
// http.DefaultClient.
func NewHydraExchanger(hydraPublicURL, audience string, client *http.Client) *HydraExchanger {
	return &HydraExchanger{tokenURL: strings.TrimRight(hydraPublicURL, "/") + "/oauth2/token", audience: audience, client: client}
}

// Exchange runs the client_credentials grant. Hydra refusing the client maps to
// ErrInvalidCredentials; every other failure (network, 5xx) is returned as is,
// so the handler can answer 503 rather than 401.
func (h *HydraExchanger) Exchange(ctx context.Context, clientID, clientSecret string) (string, error) {
	if h.client != nil {
		ctx = context.WithValue(ctx, oauth2.HTTPClient, h.client)
	}
	cfg := clientcredentials.Config{
		ClientID: clientID, ClientSecret: clientSecret, TokenURL: h.tokenURL,
		AuthStyle:      oauth2.AuthStyleInHeader,
		EndpointParams: url.Values{"audience": {h.audience}},
	}
	token, err := cfg.Token(ctx)
	if err != nil {
		var re *oauth2.RetrieveError
		// Any 4xx is Hydra refusing this client (invalid_client, unauthorized_client,
		// invalid_request, ...): only network errors and 5xx are outages.
		if errors.As(err, &re) && re.Response != nil && re.Response.StatusCode >= 400 && re.Response.StatusCode < 500 {
			return "", ErrInvalidCredentials
		}
		return "", fmt.Errorf("registry: client credentials exchange: %w", err)
	}
	return token.AccessToken, nil
}
