package main

import (
	"context"
	"testing"

	"google.golang.org/grpc"
)

// recordingConn is a grpc.ClientConnInterface test double that records the
// full method name of every call it receives, so tests can assert which of
// two conns a given RPC was routed to without needing a real gRPC server.
type recordingConn struct {
	invoked []string
}

func (c *recordingConn) Invoke(_ context.Context, method string, _, _ any, _ ...grpc.CallOption) error {
	c.invoked = append(c.invoked, method)
	return nil
}

func (c *recordingConn) NewStream(_ context.Context, _ *grpc.StreamDesc, method string, _ ...grpc.CallOption) (grpc.ClientStream, error) {
	c.invoked = append(c.invoked, method)
	return nil, nil
}

// TestPlatformAdminRoutingConn_RoutesIamPlatformAdminServiceToPlatformAdminConn
// guards the fix for IamPlatformAdminService.WhoAmI's 404: that service is
// reachable only through Traefik's internal-only entryPoint
// (deploy/helm/traefik/dynamic/platform-admin-routers.yml, ADR-0022), never through the
// public Gateway cfg.ControlPlaneEndpoint dials for every other RPC.
func TestPlatformAdminRoutingConn_RoutesIamPlatformAdminServiceToPlatformAdminConn(t *testing.T) {
	// Arrange
	def := &recordingConn{}
	platformAdmin := &recordingConn{}
	cc := &platformAdminRoutingConn{def: def, platformAdmin: platformAdmin}

	// Act
	if err := cc.Invoke(t.Context(), "/paas.iam.v1.IamPlatformAdminService/WhoAmI", nil, nil); err != nil {
		t.Fatalf("Invoke: %v", err)
	}

	// Assert
	if len(platformAdmin.invoked) != 1 || platformAdmin.invoked[0] != "/paas.iam.v1.IamPlatformAdminService/WhoAmI" {
		t.Errorf("platformAdmin.invoked = %v, want WhoAmI routed there", platformAdmin.invoked)
	}
	if len(def.invoked) != 0 {
		t.Errorf("def.invoked = %v, want no calls routed to the default conn", def.invoked)
	}
}

// TestPlatformAdminRoutingConn_RoutesApplicationPlatformAdminServiceToPlatformAdminConn
// guards the same 404 for ApplicationPlatformAdminService: its router
// (deploy/helm/traefik/dynamic/application-platform-routers.yml) is on the internal-only
// entryPoint too, so the public Gateway does not serve it.
func TestPlatformAdminRoutingConn_RoutesApplicationPlatformAdminServiceToPlatformAdminConn(t *testing.T) {
	// Arrange
	def := &recordingConn{}
	platformAdmin := &recordingConn{}
	cc := &platformAdminRoutingConn{def: def, platformAdmin: platformAdmin}
	const method = "/paas.application.v1.ApplicationPlatformAdminService/ListOrphanedResources"

	// Act
	if err := cc.Invoke(t.Context(), method, nil, nil); err != nil {
		t.Fatalf("Invoke: %v", err)
	}

	// Assert
	if len(platformAdmin.invoked) != 1 || platformAdmin.invoked[0] != method {
		t.Errorf("platformAdmin.invoked = %v, want ListOrphanedResources routed there", platformAdmin.invoked)
	}
	if len(def.invoked) != 0 {
		t.Errorf("def.invoked = %v, want no calls routed to the default conn", def.invoked)
	}
}

// The tenant ApplicationService (and the trusted-only ApplicationPlatformService
// next to the Operator one) stay on the default conn: only the exact Operator
// service name is routed to the internal entryPoint.
func TestPlatformAdminRoutingConn_KeepsOtherApplicationServicesOnDefaultConn(t *testing.T) {
	for _, method := range []string{
		"/paas.application.v1.ApplicationService/GetApplication",
		"/paas.application.v1.ApplicationPlatformService/VerifyApplicationOwnership",
	} {
		t.Run(method, func(t *testing.T) {
			def := &recordingConn{}
			platformAdmin := &recordingConn{}
			cc := &platformAdminRoutingConn{def: def, platformAdmin: platformAdmin}

			if err := cc.Invoke(t.Context(), method, nil, nil); err != nil {
				t.Fatalf("Invoke: %v", err)
			}

			if len(def.invoked) != 1 || len(platformAdmin.invoked) != 0 {
				t.Errorf("def=%v platformAdmin=%v, want %s on the default conn only", def.invoked, platformAdmin.invoked, method)
			}
		})
	}
}

// TestPlatformAdminRoutingConn_RoutesRemainingPlatformAdminServicesToPlatformAdminConn
// guards the 404 for the Platform Admin services whose tools the Operator
// listener exposes: each one's router (deploy/helm/traefik/dynamic/*-platform-routers.yml,
// routers.yml for Organization) is on the internal-only entryPoint, so the
// public Gateway does not serve it.
func TestPlatformAdminRoutingConn_RoutesRemainingPlatformAdminServicesToPlatformAdminConn(t *testing.T) {
	for _, method := range []string{
		"/paas.organization.v1.OrganizationPlatformAdminService/CheckMembership",
		"/paas.routing.v1.RoutingPlatformAdminService/ListAllCustomDomains",
		"/paas.storage.v1.StoragePlatformAdminService/EnsureSystemBucket",
	} {
		t.Run(method, func(t *testing.T) {
			// Arrange
			def := &recordingConn{}
			platformAdmin := &recordingConn{}
			cc := &platformAdminRoutingConn{def: def, platformAdmin: platformAdmin}

			// Act
			if err := cc.Invoke(t.Context(), method, nil, nil); err != nil {
				t.Fatalf("Invoke: %v", err)
			}

			// Assert
			if len(platformAdmin.invoked) != 1 || platformAdmin.invoked[0] != method {
				t.Errorf("platformAdmin.invoked = %v, want %s routed there", platformAdmin.invoked, method)
			}
			if len(def.invoked) != 0 {
				t.Errorf("def.invoked = %v, want no calls routed to the default conn", def.invoked)
			}
		})
	}
}

// The tenant services next to those Platform Admin services keep using the
// default conn.
func TestPlatformAdminRoutingConn_KeepsTenantRoutingStorageOrganizationOnDefaultConn(t *testing.T) {
	for _, method := range []string{
		"/paas.organization.v1.OrganizationService/GetOrganization",
		"/paas.routing.v1.RoutingService/GetCustomDomain",
		"/paas.storage.v1.StorageService/GetBucket",
	} {
		t.Run(method, func(t *testing.T) {
			def := &recordingConn{}
			platformAdmin := &recordingConn{}
			cc := &platformAdminRoutingConn{def: def, platformAdmin: platformAdmin}

			if err := cc.Invoke(t.Context(), method, nil, nil); err != nil {
				t.Fatalf("Invoke: %v", err)
			}

			if len(def.invoked) != 1 || len(platformAdmin.invoked) != 0 {
				t.Errorf("def=%v platformAdmin=%v, want %s on the default conn only", def.invoked, platformAdmin.invoked, method)
			}
		})
	}
}

// TestPlatformAdminRoutingConn_RoutesEverythingElseToDefaultConn guards the
// common case: every other proto-annotated RPC keeps going through the same
// Gateway connection as before this fix.
func TestPlatformAdminRoutingConn_RoutesEverythingElseToDefaultConn(t *testing.T) {
	// Arrange
	def := &recordingConn{}
	platformAdmin := &recordingConn{}
	cc := &platformAdminRoutingConn{def: def, platformAdmin: platformAdmin}

	// Act
	if err := cc.Invoke(t.Context(), "/paas.iam.v1.IamAdminService/GetCurrentUser", nil, nil); err != nil {
		t.Fatalf("Invoke: %v", err)
	}

	// Assert
	if len(def.invoked) != 1 || def.invoked[0] != "/paas.iam.v1.IamAdminService/GetCurrentUser" {
		t.Errorf("def.invoked = %v, want GetCurrentUser routed there", def.invoked)
	}
	if len(platformAdmin.invoked) != 0 {
		t.Errorf("platformAdmin.invoked = %v, want no calls routed to the platform-admin conn", platformAdmin.invoked)
	}
}

// TestPlatformAdminRoutingConn_NewStreamRoutesTheSameWay guards NewStream
// (required by grpc.ClientConnInterface, even though protomcp only ever
// calls Invoke today) so this type can never silently regress into routing
// Invoke and NewStream differently.
func TestPlatformAdminRoutingConn_NewStreamRoutesTheSameWay(t *testing.T) {
	// Arrange
	def := &recordingConn{}
	platformAdmin := &recordingConn{}
	cc := &platformAdminRoutingConn{def: def, platformAdmin: platformAdmin}

	// Act
	if _, err := cc.NewStream(t.Context(), &grpc.StreamDesc{}, "/paas.iam.v1.IamPlatformAdminService/WhoAmI"); err != nil {
		t.Fatalf("NewStream: %v", err)
	}

	// Assert
	if len(platformAdmin.invoked) != 1 {
		t.Errorf("platformAdmin.invoked = %v, want the stream routed there", platformAdmin.invoked)
	}
	if len(def.invoked) != 0 {
		t.Errorf("def.invoked = %v, want no calls routed to the default conn", def.invoked)
	}
}
