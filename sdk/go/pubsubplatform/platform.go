package pubsubplatform

import (
	"context"
	"iter"

	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// ListAllAccounts lazily iterates Pub/Sub Accounts across every Project. An
// empty projectID means no Project filter; suspendedOnly restricts the list to
// suspended Accounts.
func (c *Client) ListAllAccounts(ctx context.Context, projectID string, suspendedOnly bool) iter.Seq2[*pubsubv1.PubSubAccount, error] {
	return paging.All(func(pageToken string) ([]*pubsubv1.PubSubAccount, string, error) {
		resp, err := c.admin.ListAllAccounts(ctx, &pubsubv1.ListAllAccountsRequest{
			ProjectId:     projectID,
			SuspendedOnly: suspendedOnly,
			PageToken:     pageToken,
		})
		if err != nil {
			return nil, "", err
		}
		return resp.Accounts, resp.NextPageToken, nil
	})
}

// SuspendAccount suspends one Project's Pub/Sub Account. reason is required and
// goes to the audit log. Trusted system services only. Idempotent.
func (c *Client) SuspendAccount(ctx context.Context, projectID, reason string) (*pubsubv1.PubSubAccount, error) {
	return c.admin.SuspendAccount(ctx, &pubsubv1.SuspendAccountRequest{ProjectId: projectID, Reason: reason})
}

// ResumeAccount lifts a suspension. Trusted system services only. Idempotent.
func (c *Client) ResumeAccount(ctx context.Context, projectID string) (*pubsubv1.PubSubAccount, error) {
	return c.admin.ResumeAccount(ctx, &pubsubv1.ResumeAccountRequest{ProjectId: projectID})
}
