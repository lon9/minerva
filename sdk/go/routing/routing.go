package routing

import (
	"context"
	"iter"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"

	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateCustomDomain claims a hostname for a web Application or a Function
// (set one of the request's application_id and function_id). The returned
// domain is PENDING_DNS and lists the DNS records its owner must publish.
func (c *Client) CreateCustomDomain(ctx context.Context, req *routingv1.CreateCustomDomainRequest) (*routingv1.CustomDomain, error) {
	return c.svc.CreateCustomDomain(ctx, req)
}

// GetCustomDomain returns the custom domain identified by domainID.
func (c *Client) GetCustomDomain(ctx context.Context, projectID, domainID string) (*routingv1.CustomDomain, error) {
	return c.svc.GetCustomDomain(ctx, &routingv1.GetCustomDomainRequest{ProjectId: projectID, CustomDomainId: domainID})
}

// DomainFilter narrows ListCustomDomains. Empty fields do not filter;
// ApplicationID and FunctionID cannot be combined. Hostname is matched
// case-insensitively and finds the one live domain holding it.
type DomainFilter struct {
	EnvironmentID string
	ApplicationID string
	FunctionID    string
	Hostname      string
}

// ListCustomDomains lazily iterates the Project's custom domains, narrowed by filter.
func (c *Client) ListCustomDomains(ctx context.Context, projectID string, filter DomainFilter) iter.Seq2[*routingv1.CustomDomain, error] {
	return paging.All(func(pageToken string) ([]*routingv1.CustomDomain, string, error) {
		resp, err := c.svc.ListCustomDomains(ctx, &routingv1.ListCustomDomainsRequest{
			ProjectId: projectID, EnvironmentId: filter.EnvironmentID, ApplicationId: filter.ApplicationID, FunctionId: filter.FunctionID, Hostname: filter.Hostname, PageToken: pageToken,
		})
		if err != nil {
			return nil, "", err
		}
		return resp.CustomDomains, resp.NextPageToken, nil
	})
}

// UpdateCustomDomain changes the labels of the custom domain named by
// req.DomainId; labels is the only updatable path and replaces the whole set.
func (c *Client) UpdateCustomDomain(ctx context.Context, req *routingv1.UpdateCustomDomainRequest) (*routingv1.CustomDomain, error) {
	return c.svc.UpdateCustomDomain(ctx, req)
}

// VerifyCustomDomain re-checks the domain's DNS records now instead of waiting
// for the next scheduled check.
func (c *Client) VerifyCustomDomain(ctx context.Context, projectID, domainID string) (*routingv1.CustomDomain, error) {
	return c.svc.VerifyCustomDomain(ctx, &routingv1.VerifyCustomDomainRequest{ProjectId: projectID, CustomDomainId: domainID})
}

// DeleteCustomDomain deletes the domain and stops serving it.
func (c *Client) DeleteCustomDomain(ctx context.Context, projectID, domainID string) (*routingv1.CustomDomain, error) {
	resp, err := c.svc.DeleteCustomDomain(ctx, &routingv1.DeleteCustomDomainRequest{ProjectId: projectID, CustomDomainId: domainID})
	if err != nil {
		return nil, err
	}
	return resp.GetCustomDomain(), nil
}

// GetLimits returns the Project's custom domain count limit and how many it has.
func (c *Client) GetLimits(ctx context.Context, projectID string) ([]*commonv1.ResourceLimit, error) {
	resp, err := c.svc.GetLimits(ctx, &routingv1.GetLimitsRequest{ProjectId: projectID})
	if err != nil {
		return nil, err
	}
	return resp.Limits, nil
}
