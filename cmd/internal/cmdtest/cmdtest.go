// Package cmdtest holds test helpers shared by the cmd/* mains' tests that
// prove a dial helper's connection carries OTel client spans: a fake Hydra
// token endpoint, minimal fake gRPC peers, and an in-memory TracerProvider.
package cmdtest

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

// HydraPublicURL stands in for Hydra's public endpoint so a dial helper's
// PerRPCCredentials can fetch a real bearer token without a real Hydra
// instance. The token endpoint is TokenURL(t)-style: HydraPublicURL(t) +
// "/oauth2/token".
func HydraPublicURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "fake-token", "token_type": "bearer", "expires_in": 600})
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// TokenURL is HydraPublicURL with the token endpoint path appended.
func TokenURL(t *testing.T) string {
	t.Helper()
	return HydraPublicURL(t) + "/oauth2/token"
}

// serve starts a gRPC server on a loopback port, registering its services via
// register, and returns its address. The server stops on test cleanup.
func serve(t *testing.T, register func(*grpc.Server)) string {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer()
	register(srv)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return lis.Addr().String()
}

// iamPlatformAdminServer answers only ListOperators - enough to prove a call
// reaches it.
type iamPlatformAdminServer struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer
}

func (iamPlatformAdminServer) ListOperators(context.Context, *iamv1.ListOperatorsRequest) (*iamv1.ListOperatorsResponse, error) {
	return &iamv1.ListOperatorsResponse{}, nil
}

// StartIAMPlatformAdminServer serves a minimal IamPlatformAdminService.
func StartIAMPlatformAdminServer(t *testing.T) (addr string) {
	return serve(t, func(s *grpc.Server) { iamv1.RegisterIamPlatformAdminServiceServer(s, iamPlatformAdminServer{}) })
}

// iamAdminServer answers only GetCurrentUser - enough to prove a call reaches it.
type iamAdminServer struct {
	iamv1.UnimplementedIamAdminServiceServer
}

func (iamAdminServer) GetCurrentUser(context.Context, *iamv1.GetCurrentUserRequest) (*iamv1.User, error) {
	return &iamv1.User{}, nil
}

// StartIAMAdminServer serves a minimal IamAdminService.
func StartIAMAdminServer(t *testing.T) (addr string) {
	return serve(t, func(s *grpc.Server) { iamv1.RegisterIamAdminServiceServer(s, iamAdminServer{}) })
}

// organizationPlatformAdminServer answers only CheckMembership - enough to
// prove a call reaches it.
type organizationPlatformAdminServer struct {
	organizationv1.UnimplementedOrganizationPlatformAdminServiceServer
}

func (organizationPlatformAdminServer) CheckMembership(context.Context, *organizationv1.CheckMembershipRequest) (*organizationv1.CheckMembershipResponse, error) {
	return &organizationv1.CheckMembershipResponse{}, nil
}

// StartOrganizationPlatformAdminServer serves a minimal
// OrganizationPlatformAdminService.
func StartOrganizationPlatformAdminServer(t *testing.T) (addr string) {
	return serve(t, func(s *grpc.Server) {
		organizationv1.RegisterOrganizationPlatformAdminServiceServer(s, organizationPlatformAdminServer{})
	})
}

// serviceOperatorServer answers only DescribeCatalog - enough to prove a call
// reaches it.
type serviceOperatorServer struct {
	serviceoperatorv1.UnimplementedServiceOperatorServiceServer
}

func (serviceOperatorServer) DescribeCatalog(context.Context, *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return &serviceoperatorv1.DescribeCatalogResponse{}, nil
}

// StartServiceOperatorServer serves a minimal ServiceOperatorService.
func StartServiceOperatorServer(t *testing.T) (addr string) {
	return serve(t, func(s *grpc.Server) {
		serviceoperatorv1.RegisterServiceOperatorServiceServer(s, serviceOperatorServer{})
	})
}

// InstallInMemoryTracerProvider swaps the process-global TracerProvider for
// one backed by an in-memory exporter, restoring the previous provider on
// cleanup, mirroring pkg/authz's identical test helper.
func InstallInMemoryTracerProvider(t *testing.T) *tracetest.InMemoryExporter {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSyncer(exporter),
		sdktrace.WithResource(resource.NewSchemaless()),
	)
	prevTP := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() {
		_ = tp.Shutdown(context.Background())
		otel.SetTracerProvider(prevTP)
	})
	return exporter
}

// CountClientSpans counts the exported spans of kind CLIENT.
func CountClientSpans(exporter *tracetest.InMemoryExporter) int {
	var n int
	for _, span := range exporter.GetSpans() {
		if span.SpanKind == trace.SpanKindClient {
			n++
		}
	}
	return n
}
