package main

import (
	"net/http"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/observability"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// maxConnectionAgeGrace is how long a connection past MaxConnectionAge may
// keep finishing its in-flight calls before the server closes it.
const maxConnectionAgeGrace = 30 * time.Second

// newGRPCServer builds the ingest gRPC server around the given
// NotificationIngestService handler (services/notification.IngestServer in
// production). auth runs before every call reaches the handler
// (services/notification.NewIngestAuthInterceptor in production, ADR-0050
// reused). It is a required argument, and nil panics, so an unauthenticated
// ingest server cannot be built by leaving it out. Streams are refused
// outright (denyStreams) because auth is unary only.
//
// extra serves tests. A grpc.UnaryInterceptor passed in it runs BEFORE auth
// (grpc-go runs that single interceptor first, then the chained ones), so it
// must never be used to do anything an unauthenticated caller should not
// reach.
func newGRPCServer(cfg config, ingest notificationv1.NotificationIngestServiceServer, auth grpc.UnaryServerInterceptor, extra ...grpc.ServerOption) *grpc.Server {
	if auth == nil {
		panic("notification-worker: newGRPCServer requires an auth interceptor")
	}
	if ingest == nil {
		// grpc-go skips its interface check for a nil handler, so the first
		// call would panic instead of the constructor.
		panic("notification-worker: newGRPCServer requires an ingest handler")
	}
	opts := append([]grpc.ServerOption{
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.ChainUnaryInterceptor(auth),
		grpc.ChainStreamInterceptor(denyStreams),
		grpc.KeepaliveParams(keepalive.ServerParameters{
			MaxConnectionAge:      cfg.GRPCMaxConnectionAge,
			MaxConnectionAgeGrace: maxConnectionAgeGrace,
		}),
	}, extra...)
	srv := grpc.NewServer(opts...)
	notificationv1.RegisterNotificationIngestServiceServer(srv, ingest)
	return srv
}

// denyStreams refuses every streaming call. NotificationIngestService has
// only the unary PublishEvents, and the auth interceptor does not cover
// streams: a streaming RPC added later must get its own authentication
// before it is allowed.
func denyStreams(_ any, _ grpc.ServerStream, _ *grpc.StreamServerInfo, _ grpc.StreamHandler) error {
	return status.Error(codes.PermissionDenied, "streaming calls are not supported")
}

// newMetricsMux serves the Prometheus scrape endpoint (observability-design.md
// 15章), on its own listener since the ingest port speaks gRPC only.
// pprofEnabled additionally mounts /debug/pprof/ (2026-09-26 perf-testing
// decision, mirroring cmd/audit-writer's newMetricsMux), off by default
// since it reveals runtime internals.
func newMetricsMux(pprofEnabled bool) *http.ServeMux {
	return observability.NewMetricsMux(pprofEnabled)
}
