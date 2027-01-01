// Package traefik holds Traefik's dynamic configuration for minerva's
// ForwardAuth setup and a test that guards its anti-spoofing and wiring
// decisions (docs/design/iam-service-design.md, 3章).
package traefik

import (
	"os"
	"testing"

	"gopkg.in/yaml.v3"
)

// Only the fields these tests assert on; middlewares.yml may carry more.
type middlewaresConfig struct {
	HTTP struct {
		Middlewares map[string]struct {
			Headers *struct {
				CustomRequestHeaders map[string]string `yaml:"customRequestHeaders"`
			} `yaml:"headers"`
			ForwardAuth *struct {
				Address             string   `yaml:"address"`
				AuthResponseHeaders []string `yaml:"authResponseHeaders"`
				TrustForwardHeader  *bool    `yaml:"trustForwardHeader"`
				MaxResponseBodySize *int64   `yaml:"maxResponseBodySize"`
			} `yaml:"forwardAuth"`
			RateLimit *struct {
				Average         int `yaml:"average"`
				Burst           int `yaml:"burst"`
				SourceCriterion struct {
					RequestHeaderName string `yaml:"requestHeaderName"`
				} `yaml:"sourceCriterion"`
			} `yaml:"rateLimit"`
			Chain *struct {
				Middlewares []string `yaml:"middlewares"`
			} `yaml:"chain"`
		} `yaml:"middlewares"`
	} `yaml:"http"`
}

// middlewaresFiles are the ForwardAuth middleware definitions that must stay
// in lockstep: production, and the local-dev copy that only rewrites the
// forwardAuth address (see local/middlewares.yml's header comment).
var middlewaresFiles = []string{"middlewares.yml", "../../../dev/traefik/local/middlewares.yml"}

func loadConfig(t *testing.T, path string) middlewaresConfig {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var cfg middlewaresConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	return cfg
}

// forEachMiddlewaresFile runs body once per file in middlewaresFiles.
func forEachMiddlewaresFile(t *testing.T, body func(t *testing.T, cfg middlewaresConfig)) {
	t.Helper()
	for _, path := range middlewaresFiles {
		t.Run(path, func(t *testing.T) { body(t, loadConfig(t, path)) })
	}
}

// forwardedPrincipalHeaders is every header ForwardAuth sets from the
// verified token (services/iam/authz/forwardauth). Each one MUST be both
// stripped from client requests and listed in authResponseHeaders: a header
// that is forwarded but not stripped lets a client that ForwardAuth would
// not set it for (a non-operator, say) supply it itself and be believed by
// the downstream guard (ADR-0049 Risks).
var forwardedPrincipalHeaders = []string{
	"X-Minerva-Principal-Type",
	"X-Minerva-Principal-Id",
	"X-Minerva-Principal-Operator",
	"X-Minerva-Principal-Trusted-System-Service",
	"X-Minerva-Principal-Service-Name",
	"X-Minerva-Principal-Service-Group",
	"X-Minerva-Principal-Client-Id",
}

// TestMiddlewares_StripsClientSuppliedPrincipalHeaders guards design doc 3's
// anti-spoofing requirement: a header-clearing middleware must exist that
// blanks both principal headers, so a client can never inject them itself.
func TestMiddlewares_StripsClientSuppliedPrincipalHeaders(t *testing.T) {
	forEachMiddlewaresFile(t, assertStripsClientSuppliedPrincipalHeaders)
}

func assertStripsClientSuppliedPrincipalHeaders(t *testing.T, cfg middlewaresConfig) {
	strip, ok := cfg.HTTP.Middlewares["minerva-strip-forwarded-principal-headers"]
	if !ok {
		t.Fatal(`middleware "minerva-strip-forwarded-principal-headers" not found`)
	}
	if strip.Headers == nil {
		t.Fatal("strip middleware has no headers.customRequestHeaders block")
	}
	for _, h := range forwardedPrincipalHeaders {
		v, ok := strip.Headers.CustomRequestHeaders[h]
		if !ok {
			t.Errorf("customRequestHeaders is missing %q", h)
			continue
		}
		if v != "" {
			t.Errorf("customRequestHeaders[%q] = %q, want empty string to blank it out", h, v)
		}
	}
}

// TestMiddlewares_ForwardAuthCallsIAMAuthzAndDoesNotTrustForwardHeader
// guards design doc 3's requirement that ForwardAuth actually calls IAM
// Authz's verification endpoint (never a stand-in like a trusted inbound
// header) and forwards exactly the principal headers.
func TestMiddlewares_ForwardAuthCallsIAMAuthzAndDoesNotTrustForwardHeader(t *testing.T) {
	forEachMiddlewaresFile(t, assertForwardAuthCallsIAMAuthz)
}

func assertForwardAuthCallsIAMAuthz(t *testing.T, cfg middlewaresConfig) {
	fa, ok := cfg.HTTP.Middlewares["minerva-iam-forwardauth"]
	if !ok {
		t.Fatal(`middleware "minerva-iam-forwardauth" not found`)
	}
	if fa.ForwardAuth == nil {
		t.Fatal("minerva-iam-forwardauth has no forwardAuth block")
	}
	if fa.ForwardAuth.Address == "" {
		t.Fatal("forwardAuth.address is empty, want IAM Authz's verification endpoint")
	}
	if fa.ForwardAuth.TrustForwardHeader == nil || *fa.ForwardAuth.TrustForwardHeader {
		t.Fatal("forwardAuth.trustForwardHeader must be explicitly false: Traefik must always call IAM Authz, never trust an inbound header instead")
	}
	// Traefik 3.8 warns when it is unset (its default -1 is unlimited): the auth response is
	// headers plus a short error, so a cap costs nothing and bounds a misbehaving auth server.
	if fa.ForwardAuth.MaxResponseBodySize == nil || *fa.ForwardAuth.MaxResponseBodySize <= 0 || *fa.ForwardAuth.MaxResponseBodySize > 1<<20 {
		t.Fatalf("forwardAuth.maxResponseBodySize = %v, want a positive cap of at most 1 MiB", fa.ForwardAuth.MaxResponseBodySize)
	}
	want := map[string]bool{}
	for _, h := range forwardedPrincipalHeaders {
		want[h] = false
	}
	for _, h := range fa.ForwardAuth.AuthResponseHeaders {
		if _, ok := want[h]; !ok {
			t.Errorf("authResponseHeaders contains unexpected header %q", h)
			continue
		}
		want[h] = true
	}
	for h, seen := range want {
		if !seen {
			t.Errorf("authResponseHeaders is missing %q", h)
		}
	}
}

// TestMiddlewares_ChainStripsBeforeForwardAuth guards the ordering that
// makes the anti-spoofing defense actually work: stripping must run before
// ForwardAuth in the chain routers are meant to reference, or a
// client-supplied header could survive a ForwardAuth failure/bypass.
func TestMiddlewares_ChainStripsBeforeForwardAuth(t *testing.T) {
	forEachMiddlewaresFile(t, assertChainStripsBeforeForwardAuth)
}

func assertChainStripsBeforeForwardAuth(t *testing.T, cfg middlewaresConfig) {
	chain, ok := cfg.HTTP.Middlewares["minerva-forwardauth-chain"]
	if !ok {
		t.Fatal(`middleware "minerva-forwardauth-chain" not found`)
	}
	if chain.Chain == nil {
		t.Fatal("minerva-forwardauth-chain has no chain block")
	}
	ms := chain.Chain.Middlewares
	stripIdx, authIdx := -1, -1
	for i, m := range ms {
		switch m {
		case "minerva-strip-forwarded-principal-headers":
			stripIdx = i
		case "minerva-iam-forwardauth":
			authIdx = i
		}
	}
	if stripIdx == -1 {
		t.Fatal("chain does not include the strip middleware")
	}
	if authIdx == -1 {
		t.Fatal("chain does not include the forwardAuth middleware")
	}
	if stripIdx >= authIdx {
		t.Fatalf("chain order = %v, want strip middleware before forwardAuth middleware", ms)
	}
}

// TestMiddlewares_ChainRateLimitsPerVerifiedPrincipalAfterForwardAuth guards the
// noisy-neighbor cap on control-plane APIs: one principal's burst must not use
// up the shared services' capacity. The bucket key is the header ForwardAuth
// sets from the verified token, so the limit has to run after ForwardAuth (the
// header is only trustworthy then) and must not be a per-IP limit, which
// would pool everyone behind a NAT.
func TestMiddlewares_ChainRateLimitsPerVerifiedPrincipalAfterForwardAuth(t *testing.T) {
	forEachMiddlewaresFile(t, func(t *testing.T, cfg middlewaresConfig) {
		chain := cfg.HTTP.Middlewares["minerva-forwardauth-chain"]
		if chain.Chain == nil {
			t.Fatal("minerva-forwardauth-chain has no chain block")
		}
		authIdx, limitIdx := -1, -1
		for i, name := range chain.Chain.Middlewares {
			if name == "minerva-iam-forwardauth" {
				authIdx = i
			}
			if rl := cfg.HTTP.Middlewares[name].RateLimit; rl != nil {
				limitIdx = i
				if rl.Average <= 0 || rl.Burst <= 0 {
					t.Errorf("%s: average/burst must be positive, got %d/%d", name, rl.Average, rl.Burst)
				}
				if got := rl.SourceCriterion.RequestHeaderName; got != "X-Minerva-Principal-Id" {
					t.Errorf("%s: sourceCriterion.requestHeaderName = %q, want X-Minerva-Principal-Id", name, got)
				}
			}
		}
		if limitIdx == -1 {
			t.Fatalf("chain %v has no rateLimit middleware", chain.Chain.Middlewares)
		}
		if limitIdx < authIdx {
			t.Errorf("chain %v: rateLimit must come after forwardAuth", chain.Chain.Middlewares)
		}
	})
}
