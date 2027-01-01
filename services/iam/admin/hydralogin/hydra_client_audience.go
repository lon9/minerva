package hydralogin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// AddClientAudience makes audience requestable by clientID's client
// credentials grant (Hydra rejects any audience not pre-authorized on the
// client, see CreateClient), keeping every audience it already had. It is a
// no-op when audience is already allowed, so it is safe to repeat - the
// upgrade path for trusted services registered before an audience existed is
// simply to register them again. A missing client is an error: there is
// nothing to grant the audience to.
func (c *HydraClient) AddClientAudience(ctx context.Context, clientID, audience string) error {
	const op = "add client audience"
	current, found, err := c.clientAudience(ctx, clientID)
	if err != nil {
		return fmt.Errorf("hydralogin: %s: %w", op, err)
	}
	if !found {
		return fmt.Errorf("hydralogin: %s: client %q does not exist", op, clientID)
	}
	if slices.Contains(current, audience) {
		return nil
	}
	return c.replaceClientAudience(ctx, op, clientID, append(slices.Clone(current), audience))
}

// RemoveClientAudience revokes audience from clientID's allowed audiences,
// keeping the rest. It is a no-op when audience was not allowed, and also
// when the client no longer exists (a deleted client can obtain no token, so
// there is nothing left to revoke and Revoke stays idempotent).
func (c *HydraClient) RemoveClientAudience(ctx context.Context, clientID, audience string) error {
	const op = "remove client audience"
	current, found, err := c.clientAudience(ctx, clientID)
	if err != nil {
		return fmt.Errorf("hydralogin: %s: %w", op, err)
	}
	if !found || !slices.Contains(current, audience) {
		return nil
	}
	next := slices.DeleteFunc(slices.Clone(current), func(a string) bool { return a == audience })
	return c.replaceClientAudience(ctx, op, clientID, next)
}

// clientAudience reads clientID's currently allowed audiences via
// `GET /admin/clients/{id}`; found is false for a 404.
func (c *HydraClient) clientAudience(ctx context.Context, clientID string) (audience []string, found bool, err error) {
	u := strings.TrimSuffix(c.AdminURL, "/") + "/admin/clients/" + url.PathEscape(clientID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, false, fmt.Errorf("build get client request: %w", err)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, false, fmt.Errorf("get client: %w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, false, nil
	default:
		return nil, false, fmt.Errorf("get client: unexpected status %d", resp.StatusCode)
	}

	var body struct {
		Audience []string `json:"audience"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, false, fmt.Errorf("decode get client response: %w", err)
	}
	return body.Audience, true, nil
}

// replaceClientAudience sets clientID's allowed audiences to audience with a
// JSON Patch (RFC 6902) `replace /audience`, the same PATCH mechanism
// RotateSecret uses. An empty audience is sent as [] rather than null.
func (c *HydraClient) replaceClientAudience(ctx context.Context, op, clientID string, audience []string) error {
	if audience == nil {
		audience = []string{}
	}
	body, err := json.Marshal([]map[string]any{
		{"op": "replace", "path": "/audience", "value": audience},
	})
	if err != nil {
		return fmt.Errorf("hydralogin: %s: marshal request body: %w", op, err)
	}

	u := strings.TrimSuffix(c.AdminURL, "/") + "/admin/clients/" + url.PathEscape(clientID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, u, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("hydralogin: %s: build request: %w", op, err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("hydralogin: %s: %w", op, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("hydralogin: %s: unexpected status %d", op, resp.StatusCode)
	}
	return nil
}
