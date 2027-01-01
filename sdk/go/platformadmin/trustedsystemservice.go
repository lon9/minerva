package platformadmin

import (
	"context"
	"fmt"
	"iter"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// RegisterTrustedSystemService registers the given ServiceAccount as a
// trusted internal system service (ADR-0025). granted_by/grant_time are
// always fixed server-side to the caller and server time. serviceName/
// operatorEndpoint (ADR-0029/0030) are optional - pass "" for either to
// leave it unset; set both to also register this ServiceAccount as a
// cataloged/activatable service reachable by name (InitializeServiceCatalog,
// Project Service's EnableService). serviceGroup (ADR-0098) is optional too: the
// service this ServiceAccount belongs to, whose group receives the service's
// self-granted RoleBindings; unlike serviceName it may be shared by several
// ServiceAccounts, such as one per workload cluster.
func (c *Client) RegisterTrustedSystemService(ctx context.Context, serviceAccountID, serviceName, operatorEndpoint, serviceGroup string) error {
	_, err := c.admin.RegisterTrustedSystemService(ctx, &iamv1.RegisterTrustedSystemServiceRequest{
		ServiceAccountId: serviceAccountID,
		ServiceName:      serviceName,
		OperatorEndpoint: operatorEndpoint,
		ServiceGroup:     serviceGroup,
	})
	return err
}

// InitializeServiceCatalog pulls serviceName's own permission/predefined-role
// catalog via its ServiceOperatorService.DescribeCatalog (reached at the
// operator_endpoint it registered via RegisterTrustedSystemService,
// ADR-0029) and registers it into IAM's permission catalog.
func (c *Client) InitializeServiceCatalog(ctx context.Context, serviceName string) error {
	_, err := c.admin.InitializeServiceCatalog(ctx, &iamv1.InitializeServiceCatalogRequest{
		ServiceName: serviceName,
	})
	return err
}

// RevokeTrustedSystemService revokes trust for the given ServiceAccount.
// Idempotent: revoking an unregistered service_account_id is a no-op.
func (c *Client) RevokeTrustedSystemService(ctx context.Context, serviceAccountID string) error {
	_, err := c.admin.RevokeTrustedSystemService(ctx, &iamv1.RevokeTrustedSystemServiceRequest{
		ServiceAccountId: serviceAccountID,
	})
	return err
}

// SetOperatorNotificationRecipient turns delivery of OPERATOR-scope
// notifications to the given trusted ServiceAccount on or off (ADR-0126), so an
// event-driven automation running as that ServiceAccount is delivered the same
// events a human Operator is. Idempotent. A human Operator only: a service
// account cannot enrol itself.
func (c *Client) SetOperatorNotificationRecipient(ctx context.Context, serviceAccountID string, receives bool) error {
	_, err := c.admin.SetOperatorNotificationRecipient(ctx, &iamv1.SetOperatorNotificationRecipientRequest{
		ServiceAccountId: serviceAccountID,
		Receives:         receives,
	})
	return err
}

// ListTrustedSystemServices lazily iterates every registered trusted system
// service.
func (c *Client) ListTrustedSystemServices(ctx context.Context) iter.Seq2[*iamv1.TrustedSystemService, error] {
	return paging.All(func(pageToken string) ([]*iamv1.TrustedSystemService, string, error) {
		resp, err := c.admin.ListTrustedSystemServices(ctx, &iamv1.ListTrustedSystemServicesRequest{PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.TrustedSystemServices, resp.NextPageToken, nil
	})
}

// GrantRoleToServiceGroup is called by a trusted system service itself (with its
// own ServiceAccount credentials), not by a human Operator
// (docs/design/operator-cli-sdk-design.md 6 章) - exposed here for SDK completeness only.
// IAM binds roleName on projectID to the caller's service group (ADR-0098); the
// role must be one the service declared in its DescribeCatalog grantable_roles.
func (c *Client) GrantRoleToServiceGroup(ctx context.Context, projectID, roleName string) (*iamv1.RoleBinding, error) {
	return c.admin.GrantRoleToServiceGroup(ctx, &iamv1.GrantRoleToServiceGroupRequest{
		ProjectId: projectID,
		RoleName:  roleName,
	})
}

// GrantRoleToProjectAgent is called by a trusted system service itself, not by a
// human Operator - exposed here for SDK completeness only (ADR-0132). IAM binds
// roleName on projectID to that Project's own agent (project-agent:<projectID>),
// derived from projectID; the role must be one the caller declared in its
// DescribeCatalog grantable_roles.
func (c *Client) GrantRoleToProjectAgent(ctx context.Context, projectID, roleName string) (*iamv1.RoleBinding, error) {
	return c.admin.GrantRoleToProjectAgent(ctx, &iamv1.GrantRoleToProjectAgentRequest{
		ProjectId: projectID,
		RoleName:  roleName,
	})
}

// GetTrustedSystemServiceByName returns the trusted system service registered
// under serviceName, including its operator_endpoint. NOT_FOUND when none is
// registered. Callable by an Operator or by a trusted system service.
func (c *Client) GetTrustedSystemServiceByName(ctx context.Context, serviceName string) (*iamv1.TrustedSystemService, error) {
	return c.admin.GetTrustedSystemServiceByName(ctx, &iamv1.GetTrustedSystemServiceByNameRequest{ServiceName: serviceName})
}

// ListRegisteredServices returns every registered service that has a
// service_name, with its lifecycle declaration (ADR-0075). The registry is
// small, so the result is not paginated. Callable by an Operator or by a
// trusted system service.
func (c *Client) ListRegisteredServices(ctx context.Context) ([]*iamv1.RegisteredService, error) {
	resp, err := c.admin.ListRegisteredServices(ctx, &iamv1.ListRegisteredServicesRequest{})
	if err != nil {
		return nil, err
	}
	return resp.Services, nil
}

// CheckClusterTokenTrust asks whether IAM accepts the signature and issuer of a
// workload cluster's token issued for pkg/clustertrust.Audience, and returns
// that cluster and the token's subject (ADR-0147). A refusal is
// FailedPrecondition with the reason.
func (c *Client) CheckClusterTokenTrust(ctx context.Context, token string) (*iamv1.CheckClusterTokenTrustResponse, error) {
	resp, err := c.admin.CheckClusterTokenTrust(ctx, &iamv1.CheckClusterTokenTrustRequest{Token: token})
	if err != nil {
		return nil, fmt.Errorf("platformadmin: check cluster token trust: %w", err)
	}
	return resp, nil
}

// JoinServiceGroup adds an ordinary ServiceAccount to service's group
// (<service>-controllers in the internal Project, ADR-0151), creating the group
// if absent. The account is not registered as a trusted system service; it gains
// only the roles bound to the group. Idempotent. Operator only.
func (c *Client) JoinServiceGroup(ctx context.Context, serviceAccountID, service string) error {
	_, err := c.admin.JoinServiceGroup(ctx, &iamv1.JoinServiceGroupRequest{ServiceAccountId: serviceAccountID, Service: service})
	return err
}

// LeaveServiceGroup removes the ServiceAccount from service's group.
// Idempotent: a ServiceAccount that is not a member succeeds. Operator only.
func (c *Client) LeaveServiceGroup(ctx context.Context, serviceAccountID, service string) error {
	_, err := c.admin.LeaveServiceGroup(ctx, &iamv1.LeaveServiceGroupRequest{ServiceAccountId: serviceAccountID, Service: service})
	return err
}
