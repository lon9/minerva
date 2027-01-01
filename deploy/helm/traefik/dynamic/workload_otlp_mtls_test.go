package traefik

import (
	"slices"
	"strings"
	"testing"
)

// Workload clusters export their control-plane traces straight to the
// Platform's otel-collector over OTLP/gRPC (ADR-0131). The collector has no
// caller authentication and ForwardAuth cannot front a gRPC exporter, so the
// route is mutual TLS like workload-iam-authz: only a client certificate
// signed by the workload-client CA gets through. These tests pin that posture.

const (
	workloadOTLPRouter = "workload-otlp"
	workloadOTLPTLSOpt = "traefik-workload-otlp-mtls@kubernetescrd"
)

func TestWorkloadOTLPRouter_IsTraceExportOnlyAndRequiresAClientCertificate(t *testing.T) {
	cfg := loadMTLSConfig(t)
	r, ok := cfg.HTTP.Routers[workloadOTLPRouter]
	if !ok {
		t.Fatalf("router %q not found", workloadOTLPRouter)
	}
	if want := "Host(`otlp.minerva.example`) && PathPrefix(`/opentelemetry.proto.collector.trace.v1.TraceService/`)"; r.Rule != want {
		t.Fatalf("rule = %q, want %q (only the trace export RPC, on its own host; metrics and logs are not accepted)", r.Rule, want)
	}
	if !slices.Equal(r.EntryPoints, []string{workloadEntryPoint}) {
		t.Fatalf("entryPoints = %v, want only %q", r.EntryPoints, workloadEntryPoint)
	}
	if r.TLS == nil || r.TLS.Options != workloadOTLPTLSOpt {
		t.Fatalf("tls = %+v, want options %q (a router without tls would serve plaintext)", r.TLS, workloadOTLPTLSOpt)
	}
	for _, m := range r.Middlewares {
		if strings.Contains(m, "forwardauth") {
			t.Fatalf("middlewares = %v: the OTLP exporter cannot answer a ForwardAuth challenge", r.Middlewares)
		}
	}
	if !slices.Contains(r.Middlewares, "minerva-strip-forwarded-principal-headers") {
		t.Fatalf("middlewares = %v, want the principal-header strip", r.Middlewares)
	}
}

func TestWorkloadOTLPService_IsTheCollectorGRPCPort(t *testing.T) {
	cfg := loadRoutersConfigFile(t, workloadIAMAuthzFile)
	r := cfg.HTTP.Routers[workloadOTLPRouter]
	svc := cfg.HTTP.Services[r.Service]
	if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != "h2c://otel-collector.monitoring.svc.cluster.local:4317" {
		t.Fatalf("service %q servers = %v, want [h2c://otel-collector.monitoring.svc.cluster.local:4317]", r.Service, svc.LoadBalancer.Servers)
	}
}

func TestWorkloadOTLPRouter_IsRateLimitedPerSource(t *testing.T) {
	cfg := loadRoutersConfigFile(t, workloadIAMAuthzFile)
	r := cfg.HTTP.Routers[workloadOTLPRouter]
	for _, m := range r.Middlewares {
		if rl := cfg.HTTP.Middlewares[m].RateLimit; rl != nil && rl.Average > 0 {
			return
		}
	}
	t.Fatalf("middlewares = %v, want a rateLimit with a positive average", r.Middlewares)
}
