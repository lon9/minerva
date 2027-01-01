package config

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// discoveryPath is IAM Admin's public connection-settings document
// (IMP-46). It sits under /iam/device with the device grant's pages.
const discoveryPath = "/iam/device/config"

// Discovery is the connection settings IAM Admin publishes at discoveryPath.
type Discovery struct {
	ClientID                    string `json:"client_id"`
	DeviceAuthorizationEndpoint string `json:"device_authorization_endpoint"`
	TokenEndpoint               string `json:"token_endpoint"`
	Endpoint                    string `json:"endpoint"`
	OperatorEndpoint            string `json:"operator_endpoint"`
}

// Discover fetches the connection settings from baseURL (this instance's
// public URL, e.g. https://iam.example).
func Discover(ctx context.Context, client *http.Client, baseURL string) (Discovery, error) {
	if !strings.HasPrefix(baseURL, "http://") && !strings.HasPrefix(baseURL, "https://") {
		return Discovery{}, fmt.Errorf("config: --url %q must start with http:// or https://", baseURL)
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	u := strings.TrimSuffix(baseURL, "/") + discoveryPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return Discovery{}, fmt.Errorf("config: build request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return Discovery{}, fmt.Errorf("config: fetch connection settings from %s: %w", u, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Discovery{}, fmt.Errorf("config: fetch connection settings from %s: HTTP %d (is --url this instance's public IAM URL, with the CLI login enabled?)", u, resp.StatusCode)
	}
	var d Discovery
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&d); err != nil {
		return Discovery{}, fmt.Errorf("config: parse connection settings from %s: %w", u, err)
	}
	if d.ClientID == "" || d.DeviceAuthorizationEndpoint == "" || d.TokenEndpoint == "" {
		return Discovery{}, fmt.Errorf("config: connection settings from %s are incomplete", u)
	}
	return d, nil
}
