package traefik

import (
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const loginRouter = "iam-login-flow"

// TestLoginRouters_RouterHasNoForwardAuthMiddleware guards why the router
// exists: Hydra sends the browser to /iam/login before it has any token, so
// ForwardAuth would reject every login.
func TestLoginRouters_RouterHasNoForwardAuthMiddleware(t *testing.T) {
	cfg := loadRoutersConfigFile(t, "login-routers.yml")
	r, ok := cfg.HTTP.Routers[loginRouter]
	if !ok {
		t.Fatalf("router %q not found", loginRouter)
	}
	if slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
		t.Fatalf("middlewares = %v, must not include minerva-forwardauth-chain", r.Middlewares)
	}
}

// TestLoginRouters_RuleNeverExposesTheTokenHook guards that only the browser
// flow is public: /iam/token-hook is called by Hydra inside the cluster and
// must never be reachable from the web entryPoint.
func TestLoginRouters_RuleNeverExposesTheTokenHook(t *testing.T) {
	cfg := loadRoutersConfigFile(t, "login-routers.yml")
	rule := cfg.HTTP.Routers[loginRouter].Rule
	// /iam/device is a PathPrefix, so it also covers /iam/device/confirm (the
	// device-grant confirmation POST).
	if !strings.Contains(rule, "PathPrefix(`/iam/device`)") {
		t.Errorf("rule %q must use PathPrefix(`/iam/device`) so /iam/device/confirm is routed", rule)
	}
	for _, want := range []string{"/iam/login", "/iam/consent", "/iam/logout", "/iam/device"} {
		if !strings.Contains(rule, want) {
			t.Errorf("rule %q does not cover %s", rule, want)
		}
	}
	if strings.Contains(rule, "token-hook") || strings.Contains(rule, "PathPrefix(`/iam`)") {
		t.Fatalf("rule %q must not expose /iam/token-hook", rule)
	}
}

func TestLoginRouters_RouterIsOnTheWebEntryPointAndOutranksTheStaticCatchAll(t *testing.T) {
	cfg := loadRoutersConfigFile(t, "login-routers.yml")
	r := cfg.HTTP.Routers[loginRouter]
	if !slices.Equal(r.EntryPoints, []string{"web"}) {
		t.Fatalf("entryPoints = %v, want [web]", r.EntryPoints)
	}
	static := loadRoutersConfig(t).HTTP.Routers["web-console-static"]
	if r.Priority == nil || static.Priority == nil || *r.Priority <= *static.Priority {
		t.Fatalf("priority = %v, want an explicit priority above web-console-static's %v", r.Priority, static.Priority)
	}
}

func TestLoginRouters_ServiceTargetsIAMAdminPublicListener(t *testing.T) {
	cfg := loadRoutersConfigFile(t, "login-routers.yml")
	svc, ok := cfg.HTTP.Services[cfg.HTTP.Routers[loginRouter].Service]
	if !ok || len(svc.LoadBalancer.Servers) != 1 {
		t.Fatalf("service for %q missing or not a single server", loginRouter)
	}
	if got := svc.LoadBalancer.Servers[0].URL; got != "http://iam-admin.iam.svc.cluster.local" {
		t.Fatalf("backend = %q, want http://iam-admin.iam.svc.cluster.local", got)
	}
}

// loginRateLimitMiddleware is defined in login-routers.yml itself so the
// router and its limit cannot drift apart across files.
const loginRateLimitMiddleware = "minerva-login-ratelimit"

// TestLoginRouters_RouterIsRateLimitedPerClientIP guards CF-08/SEC-016: the
// login and device routes are reachable before any token exists, so the only
// brake on code guessing and Hydra/IdP load is a per-client-IP limit.
func TestLoginRouters_RouterIsRateLimitedPerClientIP(t *testing.T) {
	cfg := loadRoutersConfigFile(t, "login-routers.yml")
	if !slices.Contains(cfg.HTTP.Routers[loginRouter].Middlewares, loginRateLimitMiddleware) {
		t.Fatalf("middlewares = %v, want %s", cfg.HTTP.Routers[loginRouter].Middlewares, loginRateLimitMiddleware)
	}

	data, err := os.ReadFile("login-routers.yml")
	if err != nil {
		t.Fatalf("read login-routers.yml: %v", err)
	}
	var mw struct {
		HTTP struct {
			Middlewares map[string]struct {
				RateLimit *struct {
					Average         int `yaml:"average"`
					Burst           int `yaml:"burst"`
					SourceCriterion struct {
						RequestHeaderName string         `yaml:"requestHeaderName"`
						RequestHost       bool           `yaml:"requestHost"`
						IPStrategy        map[string]any `yaml:"ipStrategy"`
					} `yaml:"sourceCriterion"`
				} `yaml:"rateLimit"`
			} `yaml:"middlewares"`
		} `yaml:"http"`
	}
	if err := yaml.Unmarshal(data, &mw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	rl := mw.HTTP.Middlewares[loginRateLimitMiddleware].RateLimit
	if rl == nil {
		t.Fatalf("middleware %s has no rateLimit", loginRateLimitMiddleware)
	}
	if rl.Average <= 0 || rl.Burst < rl.Average {
		t.Errorf("average=%d burst=%d, want average > 0 and burst >= average", rl.Average, rl.Burst)
	}
	if rl.SourceCriterion.RequestHeaderName != "" || rl.SourceCriterion.RequestHost {
		t.Errorf("sourceCriterion = %+v, must key on the client IP, not a client-chosen header or host", rl.SourceCriterion)
	}
}

// The registration endpoint is public and unauthenticated (ADR-0165), so it must
// be routed on its own with a tight per-IP limit and a body cap, never riding on
// the login router's looser limit.
func TestLoginRouters_RegisterRouteIsLimitedAndBodyCapped(t *testing.T) {
	// Arrange
	cfg := loadRoutersConfigFile(t, "login-routers.yml")

	// Act
	r, ok := cfg.HTTP.Routers["iam-register"]

	// Assert
	if !ok {
		t.Fatal("router iam-register not found")
	}
	if r.Rule != "Path(`/iam/register`)" {
		t.Errorf("rule = %q, want exactly Path(`/iam/register`)", r.Rule)
	}
	for _, want := range []string{"minerva-register-ratelimit", "minerva-register-bodylimit"} {
		if !slices.Contains(r.Middlewares, want) {
			t.Errorf("middlewares = %v, want %s", r.Middlewares, want)
		}
	}
	if slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
		t.Errorf("middlewares = %v: registration happens before any token exists", r.Middlewares)
	}
	if strings.Contains(cfg.HTTP.Routers[loginRouter].Rule, "/iam/register") {
		t.Error("the login router must not carry /iam/register: it would get the looser login limit")
	}
}
