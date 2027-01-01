package main

import (
	"context"
	"strings"

	"google.golang.org/grpc"
)

// platformAdminServiceName is IamPlatformAdminService's fully qualified
// proto name (proto/paas/iam/v1/iam_platform_admin.proto) - the same literal
// deploy/helm/traefik/dynamic/platform-admin-routers.yml's PathPrefix rule matches, since
// both are routing on the same fully-qualified gRPC service name.
const platformAdminServiceName = "paas.iam.v1.IamPlatformAdminService"

// applicationPlatformAdminServiceName is ApplicationPlatformAdminService's
// fully qualified proto name (proto/paas/application/v1/application_platform_admin.proto),
// the PathPrefix of deploy/helm/traefik/dynamic/application-platform-routers.yml's router,
// which is on the internal-only entryPoint too. Only this exact name is
// routed there: the tenant ApplicationService and the trusted-only
// ApplicationPlatformService are not served by that router.
const applicationPlatformAdminServiceName = "paas.application.v1.ApplicationPlatformAdminService"

// internalEntryPointServices are the fully qualified service names Traefik
// serves only on its internal entryPoint. Each *PlatformAdminService whose
// RPCs the Operator listener exposes as tools must be listed here, otherwise
// the call goes to the public Gateway, which never routes it.
var internalEntryPointServices = []string{
	platformAdminServiceName,
	applicationPlatformAdminServiceName,
	"paas.function.v1.FunctionPlatformAdminService",
	"paas.manifest.v1.ManifestPlatformAdminService",
	"paas.database.v1.DatabasePlatformAdminService",
	"paas.metering.v1.MeteringPlatformAdminService",
	"paas.notification.v1.NotificationPlatformAdminService",
	"paas.project.v1.ProjectPlatformAdminService",
	"paas.pubsub.v1.PubSubPlatformAdminService",
	"paas.organization.v1.OrganizationPlatformAdminService",
	"paas.routing.v1.RoutingPlatformAdminService",
	"paas.storage.v1.StoragePlatformAdminService",
}

// platformAdminRoutingConn implements grpc.ClientConnInterface, splitting
// RPCs between two backends by their fully-qualified service name
// (ADR-0022, ADR-0036): IamPlatformAdminService and
// ApplicationPlatformAdminService are deliberately reachable only through Traefik's internal-only entryPoint
// (deploy/helm/traefik/dynamic/platform-admin-routers.yml), never through the public
// Gateway cfg.ControlPlaneEndpoint's *paas.Client dials for every other RPC.
// Only cmd/mcp-adapter's Operator listener builds one (ADR-0036) - the
// Tenant listener never registers an IamPlatformAdminService tool in the
// first place (protomcp.AudienceTenant), so it has nothing to route.
type platformAdminRoutingConn struct {
	def           grpc.ClientConnInterface
	platformAdmin grpc.ClientConnInterface
}

func (c *platformAdminRoutingConn) resolve(method string) grpc.ClientConnInterface {
	for _, service := range internalEntryPointServices {
		if strings.HasPrefix(method, "/"+service+"/") {
			return c.platformAdmin
		}
	}
	return c.def
}

func (c *platformAdminRoutingConn) Invoke(ctx context.Context, method string, args, reply any, opts ...grpc.CallOption) error {
	return c.resolve(method).Invoke(ctx, method, args, reply, opts...)
}

func (c *platformAdminRoutingConn) NewStream(ctx context.Context, desc *grpc.StreamDesc, method string, opts ...grpc.CallOption) (grpc.ClientStream, error) {
	return c.resolve(method).NewStream(ctx, desc, method, opts...)
}
