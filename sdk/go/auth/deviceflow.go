package auth

import (
	"context"

	"golang.org/x/oauth2"
)

// DeviceFlowConfig identifies the Hydra OAuth2 client and endpoints used for
// the CLI's Device Authorization Grant login (ADR-0018).
type DeviceFlowConfig struct {
	// ClientID is the public OAuth2 client ADR-0018/RegisterDeviceFlowClient
	// registers for the CLI (no client_secret - device flow proves
	// possession via the user_code entered in a browser instead).
	ClientID string
	// DeviceAuthURL/TokenURL are Hydra's public endpoints
	// ("/oauth2/device/auth", "/oauth2/token"), resolved from the active
	// profile (design doc 5 章).
	DeviceAuthURL string
	TokenURL      string
	// Scopes requests "openid offline_access" in production, matching what
	// RegisterDeviceFlowClient grants server-side.
	Scopes []string
}

func (c DeviceFlowConfig) oauth2Config() *oauth2.Config {
	return &oauth2.Config{
		ClientID: c.ClientID,
		Endpoint: oauth2.Endpoint{
			// A public client names itself in the body. Without this, oauth2
			// probes with an empty-secret Basic header first, on every poll that
			// is still pending.
			AuthStyle:     oauth2.AuthStyleInParams,
			DeviceAuthURL: c.DeviceAuthURL,
			TokenURL:      c.TokenURL,
		},
		Scopes: c.Scopes,
	}
}

// StartDeviceLogin requests a device code from Hydra (RFC 8628 step 1,
// ADR-0018 step 1). Callers show the returned UserCode/VerificationURI to
// the user, then pass the response to WaitForDeviceLogin.
func StartDeviceLogin(ctx context.Context, cfg DeviceFlowConfig) (*oauth2.DeviceAuthResponse, error) {
	return cfg.oauth2Config().DeviceAuth(ctx)
}

// WaitForDeviceLogin polls Hydra's token endpoint until the user completes
// authorization in their browser, or the device code expires (RFC 8628 step
// 3, ADR-0018 step 3). It blocks for the duration of that polling; ctx
// cancellation is the caller's way to abandon it early (e.g. on SIGINT).
func WaitForDeviceLogin(ctx context.Context, cfg DeviceFlowConfig, da *oauth2.DeviceAuthResponse) (*oauth2.Token, error) {
	return cfg.oauth2Config().DeviceAccessToken(ctx, da)
}
