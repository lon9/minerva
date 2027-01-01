package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/lon9/minerva/pkg/svcauth"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

// iamHydraTokenURL derives IAM Admin's own Hydra token endpoint from
// HydraPublicURL rather than a separate env var - the same "+/oauth2/token"
// derivation run()'s device-bridge wiring below already uses. Unlike
// cmd/project-admin/cmd/notification-worker, IAM Admin has no separate
// HydraTokenURL config field.
func iamHydraTokenURL(cfg config) string {
	return strings.TrimSuffix(cfg.HydraPublicURL, "/") + "/oauth2/token"
}

// dialOrganizationPlatformAdmin builds a gRPC client to
// OrganizationPlatformAdminService, authenticated as IAM Admin's own trusted
// ServiceAccount via Hydra's Client Credentials Grant (pkg/svcauth, ADR-0029)
// - mirrors cmd/project-admin/main.go's identically-shaped
// dialOrganizationPlatformAdmin (ADR-0049's claim-based trust is not
// audience-scoped, so the same token that already satisfies
// IamPlatformAdminService's own guards also satisfies
// OrganizationPlatformAdminService's requireTrustedSystemService guard, with
// no separate registration step).
func dialOrganizationPlatformAdmin(ctx context.Context, cfg config) (organizationv1.OrganizationPlatformAdminServiceClient, error) {
	client, err := svcauth.DialClient(ctx, cfg.OrganizationPlatformAdminAddr, iamHydraTokenURL(cfg), cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		organizationv1.NewOrganizationPlatformAdminServiceClient)
	if err != nil {
		return nil, fmt.Errorf("dial organization platform admin %s: %w", cfg.OrganizationPlatformAdminAddr, err)
	}
	return client, nil
}

// dialServiceOperator (ADR-0029): InitializeServiceCatalog dials whatever
// operator_endpoint the target service registered - this file never imports
// another service's Go package to learn its catalog. operator_endpoint names
// deploy/helm/traefik/dynamic's internal-entryPoint ServiceOperatorService router, not the
// target's raw listener directly, so every call must carry a Hydra-issued
// bearer token identifying IAM Admin as its own trusted ServiceAccount
// (IAM_ADMIN_HYDRA_CLIENT_ID/_SECRET) - without it, ForwardAuth (and,
// downstream, pkg/caller) rejects the call with "missing
// X-Minerva-Principal-Id header".
func dialServiceOperator(ctx context.Context, cfg config, endpoint string) (serviceoperatorv1.ServiceOperatorServiceClient, error) {
	client, err := svcauth.DialClient(ctx, endpoint, iamHydraTokenURL(cfg), cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		serviceoperatorv1.NewServiceOperatorServiceClient)
	if err != nil {
		return nil, fmt.Errorf("dial service operator %s: %w", endpoint, err)
	}
	return client, nil
}
