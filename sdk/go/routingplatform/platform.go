package routingplatform

import (
	"context"
	"iter"

	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// ListAllCustomDomains lazily iterates live custom domains across every
// Project. Empty hostname/projectID and an empty state mean "no filter"; state is one of PENDING_DNS, PROVISIONING, ACTIVE,
// DNS_MISCONFIGURED, FAILED, EXPIRED, RELEASED, DELETING;
// hostname is an exact match on the normalized form.
func (c *Client) ListAllCustomDomains(ctx context.Context, hostname, projectID string, state string) iter.Seq2[*routingv1.CustomDomain, error] {
	return paging.All(func(pageToken string) ([]*routingv1.CustomDomain, string, error) {
		resp, err := c.admin.ListAllCustomDomains(ctx, &routingv1.ListAllCustomDomainsRequest{
			Hostname: hostname, ProjectId: projectID, State: state, PageToken: pageToken,
		})
		if err != nil {
			return nil, "", err
		}
		return resp.CustomDomains, resp.NextPageToken, nil
	})
}

// ForceReleaseCustomDomain deletes the domain's CRD and moves it to RELEASED.
// reason is required; it goes to the audit log and the owning Project.
// Idempotent: an already released domain is returned unchanged.
func (c *Client) ForceReleaseCustomDomain(ctx context.Context, domainID, reason string) (*routingv1.CustomDomain, error) {
	return c.admin.ForceReleaseCustomDomain(ctx, &routingv1.ForceReleaseCustomDomainRequest{CustomDomainId: domainID, Reason: reason})
}

// BlockHostname makes an exact hostname unclaimable. Idempotent. Domains that
// already hold the hostname are not released.
func (c *Client) BlockHostname(ctx context.Context, hostname, reason string) (*routingv1.BlockedHostname, error) {
	return c.admin.BlockHostname(ctx, &routingv1.BlockHostnameRequest{Hostname: hostname, Reason: reason})
}

// UnblockHostname lifts a block.
func (c *Client) UnblockHostname(ctx context.Context, hostname string) error {
	_, err := c.admin.UnblockHostname(ctx, &routingv1.UnblockHostnameRequest{Hostname: hostname})
	return err
}

// ListBlockedHostnames lazily iterates the blocklist.
func (c *Client) ListBlockedHostnames(ctx context.Context) iter.Seq2[*routingv1.BlockedHostname, error] {
	return paging.All(func(pageToken string) ([]*routingv1.BlockedHostname, string, error) {
		resp, err := c.admin.ListBlockedHostnames(ctx, &routingv1.ListBlockedHostnamesRequest{PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.BlockedHostnames, resp.NextPageToken, nil
	})
}
