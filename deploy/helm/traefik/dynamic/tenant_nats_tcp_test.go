package traefik

import (
	"os"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

// Tenant NATS is published as a TCP router that passes TLS through by SNI
// (ADR-0046 Decision 6): Traefik never terminates it, so it cannot add ForwardAuth
// or HTTP middlewares. AuthN is the NATS JWT; this file only fixes the route.

type tcpConfig struct {
	TCP struct {
		Routers map[string]struct {
			Rule        string   `yaml:"rule"`
			Service     string   `yaml:"service"`
			EntryPoints []string `yaml:"entryPoints"`
			TLS         *struct {
				Passthrough bool `yaml:"passthrough"`
			} `yaml:"tls"`
			Middlewares []string `yaml:"middlewares"`
		} `yaml:"routers"`
		Services map[string]struct {
			LoadBalancer struct {
				Servers []struct {
					Address string `yaml:"address"`
				} `yaml:"servers"`
			} `yaml:"loadBalancer"`
		} `yaml:"services"`
	} `yaml:"tcp"`
	HTTP map[string]any `yaml:"http"`
}

func TestTenantNATSRouter_PassesTLSThroughBySNIToTheTenantNATSService(t *testing.T) {
	// Arrange
	data, err := os.ReadFile("tenant-nats-routers.yml")
	if err != nil {
		t.Fatal(err)
	}
	var cfg tcpConfig

	// Act
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}

	// Assert
	r, ok := cfg.TCP.Routers["tenant-nats"]
	if !ok {
		t.Fatal("router tenant-nats not found")
	}
	if want := "HostSNI(`nats.minerva.example`)"; r.Rule != want {
		t.Errorf("rule = %q, want %q", r.Rule, want)
	}
	if !slices.Equal(r.EntryPoints, []string{"tenantnats"}) {
		t.Errorf("entryPoints = %v, want [tenantnats]", r.EntryPoints)
	}
	if r.TLS == nil || !r.TLS.Passthrough {
		t.Error("tls.passthrough must be true: the NATS server owns the certificate")
	}
	if len(r.Middlewares) != 0 {
		t.Errorf("a TCP passthrough router takes no middlewares, got %v", r.Middlewares)
	}
	svc, ok := cfg.TCP.Services[r.Service]
	if !ok || len(svc.LoadBalancer.Servers) != 1 ||
		svc.LoadBalancer.Servers[0].Address != "nats-tenant.nats-tenant.svc.cluster.local:4222" {
		t.Errorf("service %q = %+v, want only nats-tenant client port 4222", r.Service, svc)
	}
	if len(cfg.HTTP) != 0 {
		t.Errorf("file must define TCP only, got http: %v", cfg.HTTP)
	}
}
