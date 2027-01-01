package main

import "strings"

// defaultMetricsAddr differs from orchestrator's (:9091), build-controller's
// (:9092) and storage-controller's (:9093) so every controller can run on one dev host.
const defaultMetricsAddr = ":9094"

// config holds cmd/routing-controller's env-derived wiring. The Kubernetes
// connection follows the standard KUBECONFIG / in-cluster resolution.
type config struct {
	// IssuerName is the cert-manager ClusterIssuer certificates are requested
	// from; empty defers to routing.DefaultIssuerName.
	IssuerName  string
	MetricsAddr string
}

func loadConfig(getenv func(string) string) config {
	cfg := config{MetricsAddr: defaultMetricsAddr}
	if v := strings.TrimSpace(getenv("ROUTING_CONTROLLER_METRICS_ADDR")); v != "" {
		cfg.MetricsAddr = v
	}
	cfg.IssuerName = strings.TrimSpace(getenv("ROUTING_CONTROLLER_ISSUER_NAME"))
	return cfg
}
