package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	"connectrpc.com/connect/v2"

	"connectrpc.com/otelconnect"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/usagesource"
	"github.com/lon9/minerva/proto/paas/metering/v1/meteringv1connect"
	"github.com/lon9/minerva/services/storage"
)

// usageShutdownTimeout bounds draining in-flight UsageSourceService calls on exit.
const usageShutdownTimeout = 10 * time.Second

// newUsageMux serves UsageSourceService and nothing else: no /metrics and no
// storage API. Like every internal listener it trusts Traefik's ForwardAuth
// headers, so it must only be routed on the internal entryPoint.
func newUsageMux(servers ...*connect.Server) *http.ServeMux {
	return observability.NewConnectInternalMux(servers...)
}

// usageServer is the manager Runnable that serves the object_storage meter
// from the collector's last scan (ADR-0123).
func usageServer(addr string, collector *storage.UsageCollector) (manager.Runnable, error) {
	interceptor, err := observability.NewConnectOtelInterceptor("storage-controller", otelconnect.WithTrustRemote())
	if err != nil {
		return nil, err
	}
	backend := usagesource.NewSnapshotBackend(storage.ObjectStorageMeter, "bytes", collector.Latest)
	usage := connect.NewServer(interceptor, usagesource.BindingInterceptor())
	meteringv1connect.RegisterUsageSourceServiceHandler(usage, usagesource.NewServer(backend))
	server := httpserve.NewServer(newUsageMux(usage))
	return manager.RunnableFunc(func(ctx context.Context) error {
		// "tcp4" for the WSL2/Docker Desktop localhost-forwarding reason
		// documented in cmd/iam-admin/main.go.
		listener, err := net.Listen("tcp4", addr)
		if err != nil {
			return fmt.Errorf("listen on %s: %w", addr, err)
		}
		return httpserve.All(ctx, usageShutdownTimeout, httpserve.Endpoint{Server: server, Listener: listener})
	}), nil
}
