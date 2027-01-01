package main

import (
	"context"
	"fmt"

	"github.com/lon9/minerva/pkg/svcauth"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

// dialIAMPlatformAdmin builds a gRPC client to IamPlatformAdminService,
// authenticated as Project Service's own trusted ServiceAccount via Hydra's
// Client Credentials Grant (pkg/svcauth, ADR-0025 - that ServiceAccount must
// be registered in trusted_system_services via
// IamPlatformAdminService.RegisterTrustedSystemService for
// GrantProjectAdminRole to succeed) - every call automatically carries a
// fresh bearer token (the underlying oauth2 token source refreshes it as
// needed).
func dialIAMPlatformAdmin(cfg config) (iamv1.IamPlatformAdminServiceClient, error) {
	return svcauth.DialClient(context.Background(), cfg.IAMPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		iamv1.NewIamPlatformAdminServiceClient)
}

// dialOrganizationPlatformAdmin builds a gRPC client to
// OrganizationPlatformAdminService (ADR-0058 Decision 6), authenticated as
// Project Service's own trusted ServiceAccount via the same Hydra Client
// Credentials Grant dialIAMPlatformAdmin uses - the claim identifying
// Project Service as a trusted system service (ADR-0049) is not
// audience-scoped, so the identical token that already satisfies
// IamPlatformAdminService's guard also satisfies
// OrganizationPlatformAdminService's requireTrustedSystemService guard
// (services/organization/platform_server.go), with no separate
// registration step.
func dialOrganizationPlatformAdmin(cfg config) (organizationv1.OrganizationPlatformAdminServiceClient, error) {
	return svcauth.DialClient(context.Background(), cfg.OrganizationPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		organizationv1.NewOrganizationPlatformAdminServiceClient)
}

// dialApplicationPlatform builds the client Environment status lookups use,
// authenticated like dialIAMPlatformAdmin (the trusted ServiceAccount token).
func dialApplicationPlatform(cfg config) (applicationv1.ApplicationPlatformServiceClient, error) {
	return svcauth.DialClient(context.Background(), cfg.ApplicationPlatformAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		applicationv1.NewApplicationPlatformServiceClient)
}

// dialServiceOperator (ADR-0029/0030): EnableService dials whatever
// operator_endpoint the target service is registered under - mirrors
// cmd/iam-admin's identically-shaped dialer, so this binary never imports
// another service's Go package either. operator_endpoint names
// deploy/helm/traefik/dynamic's internal-entryPoint ServiceOperatorService router, not the
// target's raw listener directly, so every call must carry the same
// Hydra-issued bearer token dialIAMPlatformAdmin already attaches - without
// it, ForwardAuth (and, downstream, pkg/caller) rejects the call with
// "missing X-Minerva-Principal-Id header".
func dialServiceOperator(ctx context.Context, cfg config, endpoint string) (serviceoperatorv1.ServiceOperatorServiceClient, error) {
	client, err := svcauth.DialClient(ctx, endpoint, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		serviceoperatorv1.NewServiceOperatorServiceClient)
	if err != nil {
		return nil, fmt.Errorf("dial service operator %s: %w", endpoint, err)
	}
	return client, nil
}
