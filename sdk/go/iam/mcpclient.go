package iam

import (
	"context"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// ListMcpClients returns the MCP clients the caller has consented to. A user has
// few of them, so there is no paging.
func (c *Client) ListMcpClients(ctx context.Context) ([]*iamv1.McpClient, error) {
	resp, err := c.admin.ListMcpClients(ctx, &iamv1.ListMcpClientsRequest{})
	if err != nil {
		return nil, err
	}
	return resp.McpClients, nil
}

// DeleteMcpClient stops and removes one of the caller's MCP clients: calls with
// the tokens it already has are refused within seconds, and the Tasks it created
// are closed, which deletes what they own (ADR-0169).
func (c *Client) DeleteMcpClient(ctx context.Context, clientID string) error {
	_, err := c.admin.DeleteMcpClient(ctx, &iamv1.DeleteMcpClientRequest{ClientId: clientID})
	return err
}
