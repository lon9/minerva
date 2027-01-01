package traefik

import (
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The Storage Service's public S3 ingress (ADR-0101): the Web Console, like the
// CLI and SDK, is an S3 client that talks to SeaweedFS with the STS session
// credentials GetStorageCredentials issued. Authentication is therefore
// SigV4 at SeaweedFS, not the Minerva JWT, so this route must NOT sit behind
// the ForwardAuth chain (it would reject every S3 request) and must not buffer
// uploads in Traefik memory.

const (
	storageS3Router    = "storage-s3"
	storageS3RateLimit = "minerva-storage-s3-ratelimit"
	storageS3Headers   = "minerva-storage-s3-headers"
)

var storageS3IngressFiles = []struct {
	name     string
	path     string
	wantHost string
	wantURL  string
}{
	{"production", "storage-s3-ingress-routers.yml", "s3.minerva.example",
		"http://seaweedfs-s3.paas-storage.svc.cluster.local:8333"},
	{"local", "../../../dev/traefik/local/storage-s3-ingress-routers.yml", "s3.localtest.me",
		"http://localhost:8333"},
}

func TestStorageS3Ingress_RouterIsHostScopedPublicAndNotForwardAuthed(t *testing.T) {
	for _, tc := range storageS3IngressFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers[storageS3Router]
			if !ok {
				t.Fatalf("router %q not found in %s", storageS3Router, tc.path)
			}
			if want := "Host(`" + tc.wantHost + "`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q", r.Rule, want)
			}
			if !slices.Equal(r.EntryPoints, []string{"web"}) {
				t.Fatalf("entryPoints = %v, want [web]", r.EntryPoints)
			}
			if hasForwardAuth(r.Middlewares) {
				t.Fatalf("middlewares = %v, want no ForwardAuth (S3 requests are SigV4-signed, not Minerva JWTs)", r.Middlewares)
			}
			if !slices.Contains(r.Middlewares, storageS3RateLimit) {
				t.Fatalf("middlewares = %v, want %s", r.Middlewares, storageS3RateLimit)
			}
			for _, m := range r.Middlewares {
				if strings.Contains(strings.ToLower(m), "buffering") {
					t.Fatalf("middleware %q would buffer uploads in Traefik memory", m)
				}
			}
			svc := cfg.HTTP.Services[r.Service]
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantURL {
				t.Fatalf("service %q servers = %v, want [%s]", r.Service, svc.LoadBalancer.Servers, tc.wantURL)
			}
		})
	}
}

// SigV4 signs the Host header, so Traefik must forward it untouched; a rewrite
// would make every signature fail.
func TestStorageS3Ingress_ForwardsTheHostHeaderUnchanged(t *testing.T) {
	for _, tc := range storageS3IngressFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			svc := cfg.HTTP.Services[cfg.HTTP.Routers[storageS3Router].Service]
			if svc.LoadBalancer.PassHostHeader != nil && !*svc.LoadBalancer.PassHostHeader {
				t.Fatalf("passHostHeader is false: SigV4 signatures cover Host and would fail")
			}
		})
	}
}

func TestStorageS3Ingress_RateLimitMiddlewareIsDefined(t *testing.T) {
	for _, tc := range storageS3IngressFiles {
		t.Run(tc.name, func(t *testing.T) {
			mw, ok := loadRegistryMiddlewares(t, tc.path)[storageS3RateLimit]
			if !ok || mw.RateLimit == nil {
				t.Fatalf("middleware %q with rateLimit not defined in %s", storageS3RateLimit, tc.path)
			}
			if mw.RateLimit.Average <= 0 || mw.RateLimit.Burst < mw.RateLimit.Average {
				t.Fatalf("rateLimit = %+v, want average > 0 and burst >= average", *mw.RateLimit)
			}
		})
	}
}

// Keeping the S3 ingress out of the ForwardAuth routers.yml means a merge cannot
// silently put the JWT check in front of it.
func TestStorageS3Ingress_NotMergedIntoPublicRoutersFile(t *testing.T) {
	for _, path := range []string{"routers.yml", "../../../dev/traefik/local/routers.yml"} {
		cfg := loadRoutersConfigFile(t, path)
		if _, ok := cfg.HTTP.Routers[storageS3Router]; ok {
			t.Fatalf("router %q must live in the storage S3 ingress file, not %s", storageS3Router, path)
		}
	}
}

// Objects are attacker-chosen content served from the S3 origin. Downloads are
// forced to attachments (verified against SeaweedFS), and nosniff keeps a
// browser from second-guessing the declared type of whatever it does render.
func TestStorageS3Ingress_AddsNosniffToEveryResponse(t *testing.T) {
	for _, tc := range storageS3IngressFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			if !slices.Contains(cfg.HTTP.Routers[storageS3Router].Middlewares, storageS3Headers) {
				t.Fatalf("middlewares = %v, want %s", cfg.HTTP.Routers[storageS3Router].Middlewares, storageS3Headers)
			}
			data, err := os.ReadFile(tc.path)
			if err != nil {
				t.Fatalf("read %s: %v", tc.path, err)
			}
			var doc struct {
				HTTP struct {
					Middlewares map[string]struct {
						Headers struct {
							CustomResponseHeaders map[string]string `yaml:"customResponseHeaders"`
						} `yaml:"headers"`
					} `yaml:"middlewares"`
				} `yaml:"http"`
			}
			if err := yaml.Unmarshal(data, &doc); err != nil {
				t.Fatalf("unmarshal %s: %v", tc.path, err)
			}
			got := doc.HTTP.Middlewares[storageS3Headers].Headers.CustomResponseHeaders["X-Content-Type-Options"]
			if got != "nosniff" {
				t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
			}
		})
	}
}
