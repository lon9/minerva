package e2e

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	iamauthz "github.com/lon9/minerva/services/iam/authz"
	"github.com/lon9/minerva/services/iam/nodeagent"
)

// TestObservability_TraceSpansSplitAcrossServices proves Phase 1 of
// docs/todo/observability-implementation-todo.md end to end: one CheckPermission
// call made through the real pkg/authz.Dial client produces multiple spans
// under a single trace, spanning the process/UDS boundaries described in
// observability-design.md 2/5章 - both when the Node Agent's UDS is
// reachable (client -> Node Agent -> IAM Authz) and when it falls back
// straight to IAM Authz.
func TestObservability_TraceSpansSplitAcrossServices(t *testing.T) {
	ctx := context.Background()

	// Installed once, like pkg/observability.Init in a real process's
	// main(): every otelgrpc StatsHandler below (including iamAuthzServer's,
	// built once and shared by both subtests) must be constructed after
	// this call - otelgrpc captures otel.GetTracerProvider() at handler
	// construction time, not per-call, so building a handler before this
	// line would silently instrument it against the pre-test default
	// provider instead of this test's exporter.
	exporter, restore := installInMemoryTracerProvider(t)
	t.Cleanup(restore)

	pool := dbtest.NewPostgres(t)

	permissionRepo := repo.NewPermissionRepository(pool)
	// CheckPermission validates permission_key against the registered
	// catalog before consulting role_bindings, so an unregistered key fails
	// fast with "unknown permission_key" - this test cares about spans, not
	// the allow/deny outcome, so it never grants the permission to anyone.
	if _, err := permissionRepo.Create(ctx, "application", "application.deploy", 0, rbac.TierAdmin); err != nil {
		t.Fatalf("register permission: %v", err)
	}

	svc := iamauthz.NewService(
		repo.NewRoleBindingRepository(pool),
		repo.NewGroupRepository(pool),
		repo.NewRoleRepository(pool),
		permissionRepo,
	)

	iamAuthzLis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	iamAuthzServer := grpc.NewServer(grpc.StatsHandler(otelgrpc.NewServerHandler()))
	iamv1.RegisterIamAuthzServiceServer(iamAuthzServer, iamauthz.NewGRPCServer(svc))
	go func() { _ = iamAuthzServer.Serve(iamAuthzLis) }()
	t.Cleanup(iamAuthzServer.Stop)
	iamAuthzAddr := iamAuthzLis.Addr().String()

	// project_id/principal_id are uuid columns (db/migrations), so a plain
	// "project-1"/"user-1" string would fail with invalid input syntax
	// before ever reaching the L1/L2/L3 lookups this test is exercising.
	principal := &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "00000000-0000-0000-0000-0000000000e1"}
	req := func() *iamv1.CheckPermissionRequest {
		return &iamv1.CheckPermissionRequest{ProjectId: "00000000-0000-0000-0000-0000000000e2", Principal: principal, PermissionKey: "application.deploy"}
	}

	t.Run("via Node Agent UDS", func(t *testing.T) {
		exporter.Reset()

		backendConn, err := grpc.NewClient(iamAuthzAddr,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
		)
		if err != nil {
			t.Fatalf("dial backend: %v", err)
		}
		defer backendConn.Close()

		socketPath := filepath.Join(t.TempDir(), "authz.sock")
		nodeAgentLis, err := net.Listen("unix", socketPath)
		if err != nil {
			t.Fatalf("listen unix: %v", err)
		}
		nodeAgentServer := grpc.NewServer(grpc.StatsHandler(otelgrpc.NewServerHandler()))
		iamv1.RegisterIamAuthzServiceServer(nodeAgentServer, nodeagent.NewServer(
			iamv1.NewIamAuthzServiceClient(backendConn),
			nodeagent.NewCache(1000, time.Minute),
		))
		go func() { _ = nodeAgentServer.Serve(nodeAgentLis) }()
		t.Cleanup(nodeAgentServer.Stop)

		client, err := authz.Dial(socketPath, "127.0.0.1:1" /* unreachable, must not be used */)
		if err != nil {
			t.Fatalf("authz.Dial: %v", err)
		}
		defer client.Close()

		rpcCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if _, err := client.CheckPermission(rpcCtx, req()); err != nil {
			t.Fatalf("CheckPermission: %v", err)
		}

		spans := exporter.GetSpans()

		assertSingleTraceWithSpanKinds(t, spans, trace.SpanKindClient, trace.SpanKindServer, trace.SpanKindClient, trace.SpanKindServer)
	})

	t.Run("fallback when UDS unreachable", func(t *testing.T) {
		exporter.Reset()

		unreachableSocket := filepath.Join(t.TempDir(), "does-not-exist.sock")
		client, err := authz.Dial(unreachableSocket, iamAuthzAddr)
		if err != nil {
			t.Fatalf("authz.Dial: %v", err)
		}
		defer client.Close()

		rpcCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if _, err := client.CheckPermission(rpcCtx, req()); err != nil {
			t.Fatalf("CheckPermission: %v", err)
		}

		spans := exporter.GetSpans()

		assertSingleTraceWithSpanKinds(t, spans, trace.SpanKindClient, trace.SpanKindServer)
	})
}

// installInMemoryTracerProvider swaps the global TracerProvider AND
// TextMapPropagator for the same pair pkg/observability.Init installs in
// production (design doc 3章), returning the exporter plus a restore func.
// Every otelgrpc StatsHandler constructed after this call (client or
// server) picks up both via otel.GetTracerProvider()/GetTextMapPropagator().
// Without a real propagator installed, otelgrpc has nothing to inject a
// traceparent header into (or extract one from), so each hop would silently
// start its own disconnected trace instead of continuing the caller's - the
// exact failure mode this test caught before this fix. The provider uses
// WithSyncer (synchronous export), so a span is visible in the exporter as
// soon as its owning RPC call returns - no ForceFlush needed.
func installInMemoryTracerProvider(t *testing.T) (*tracetest.InMemoryExporter, func()) {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSyncer(exporter),
		sdktrace.WithResource(resource.NewSchemaless()),
	)
	prevTP := otel.GetTracerProvider()
	prevPropagator := otel.GetTextMapPropagator()
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))
	return exporter, func() {
		_ = tp.Shutdown(context.Background())
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevPropagator)
	}
}

// assertSingleTraceWithSpanKinds asserts spans all share one TraceID (proof
// the trace context propagated end to end rather than each hop starting its
// own disconnected trace) and, once ordered by start time, match wantKinds
// exactly - one entry per hop in the request's path.
func assertSingleTraceWithSpanKinds(t *testing.T, spans tracetest.SpanStubs, wantKinds ...trace.SpanKind) {
	t.Helper()
	if len(spans) != len(wantKinds) {
		gotKinds := make([]trace.SpanKind, len(spans))
		for i, s := range spans {
			gotKinds[i] = s.SpanKind
		}
		t.Fatalf("got %d spans %v, want %d spans %v", len(spans), gotKinds, len(wantKinds), wantKinds)
	}

	traceID := spans[0].SpanContext.TraceID()
	for _, s := range spans {
		if s.SpanContext.TraceID() != traceID {
			t.Fatalf("expected all spans to share trace ID %s, got a span with %s (trace did not propagate end to end)", traceID, s.SpanContext.TraceID())
		}
	}

	ordered := append(tracetest.SpanStubs{}, spans...)
	for i := range ordered {
		for j := i + 1; j < len(ordered); j++ {
			if ordered[j].StartTime.Before(ordered[i].StartTime) {
				ordered[i], ordered[j] = ordered[j], ordered[i]
			}
		}
	}
	for i, want := range wantKinds {
		if ordered[i].SpanKind != want {
			t.Errorf("span %d: kind = %v, want %v (name %q)", i, ordered[i].SpanKind, want, ordered[i].Name)
		}
	}
}
