// Package operatorconsole holds the Operator Console delivery container's
// runtime-config entrypoint script and its test. The Operator Console is an
// internal-only SPA (ADR-0022); its image follows the Web Console's
// (deploy/images/web-console, ADR-0016): config is injected at container start
// so one image works across deployments.
package operatorconsole

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const scriptPath = "docker-entrypoint.d/40-generate-runtime-config.sh"

type runtimeConfig struct {
	HydraPublicURL     string `json:"hydraPublicUrl"`
	HydraIssuer        string `json:"hydraIssuer"`
	HydraClientID      string `json:"hydraClientId"`
	RedirectURI        string `json:"redirectUri"`
	APIBaseURL         string `json:"apiBaseUrl"`
	PlatformAPIBaseURL string `json:"platformApiBaseUrl"`
	GrafanaURL         string `json:"grafanaUrl"`
	AlertmanagerURL    string `json:"alertmanagerUrl"`
	RunbookURL         string `json:"runbookUrl"`
}

var baselineEnv = []string{
	"OPERATOR_CONSOLE_HYDRA_PUBLIC_URL=https://hydra.example.com/public",
	"OPERATOR_CONSOLE_HYDRA_CLIENT_ID=operator-console",
	"OPERATOR_CONSOLE_REDIRECT_URI=https://operator.example.com/auth/callback",
}

type result struct {
	config    runtimeConfig
	configRaw []byte
	csp       string
	out       []byte
	err       error
}

// run executes the script with the baseline required vars plus extraEnv,
// writing config.json and the CSP file to a fresh temp dir.
func run(t *testing.T, extraEnv ...string) result {
	t.Helper()
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	cspPath := filepath.Join(dir, "csp.conf")
	cmd := exec.Command("sh", scriptPath)
	cmd.Env = append([]string{
		"OPERATOR_CONSOLE_CONFIG_JSON_PATH=" + configPath,
		"OPERATOR_CONSOLE_CSP_PATH=" + cspPath,
	}, append(append([]string{}, baselineEnv...), extraEnv...)...)
	out, err := cmd.CombinedOutput()
	r := result{out: out, err: err}
	if err != nil {
		return r
	}
	raw, readErr := os.ReadFile(configPath)
	if readErr != nil {
		t.Fatalf("read config.json: %v", readErr)
	}
	r.configRaw = raw
	if jsonErr := json.Unmarshal(raw, &r.config); jsonErr != nil {
		t.Fatalf("config.json is not valid JSON: %v\n%s", jsonErr, raw)
	}
	cspRaw, readErr := os.ReadFile(cspPath)
	if readErr != nil {
		t.Fatalf("read csp file: %v", readErr)
	}
	r.csp = string(cspRaw)
	return r
}

func TestRuntimeConfig_WritesEveryFieldTheConsoleReads(t *testing.T) {
	r := run(t,
		"OPERATOR_CONSOLE_API_BASE_URL=https://api.example.com",
		"OPERATOR_CONSOLE_PLATFORM_API_BASE_URL=https://platform.example.com",
		"OPERATOR_CONSOLE_GRAFANA_URL=https://grafana.example.com/d/minerva",
		"OPERATOR_CONSOLE_ALERTMANAGER_URL=https://alertmanager.example.com",
		"OPERATOR_CONSOLE_RUNBOOK_URL=https://docs.example.com/RUNBOOK",
	)
	if r.err != nil {
		t.Fatalf("run: %v\n%s", r.err, r.out)
	}
	want := runtimeConfig{
		HydraPublicURL:     "https://hydra.example.com/public",
		HydraClientID:      "operator-console",
		RedirectURI:        "https://operator.example.com/auth/callback",
		APIBaseURL:         "https://api.example.com",
		PlatformAPIBaseURL: "https://platform.example.com",
		GrafanaURL:         "https://grafana.example.com/d/minerva",
		AlertmanagerURL:    "https://alertmanager.example.com",
		RunbookURL:         "https://docs.example.com/RUNBOOK",
	}
	if r.config != want {
		t.Fatalf("config = %+v, want %+v", r.config, want)
	}
}

// The Console shows a monitoring link only when its URL is set, so an unset
// variable must leave the key empty (the SPA treats "" as absent).
func TestRuntimeConfig_MonitoringURLsAndAPIBasesDefaultToEmpty(t *testing.T) {
	r := run(t)
	if r.err != nil {
		t.Fatalf("run: %v\n%s", r.err, r.out)
	}
	if r.config.GrafanaURL != "" || r.config.AlertmanagerURL != "" || r.config.RunbookURL != "" {
		t.Fatalf("monitoring URLs = %q %q %q, want all empty", r.config.GrafanaURL, r.config.AlertmanagerURL, r.config.RunbookURL)
	}
	if r.config.APIBaseURL != "" || r.config.PlatformAPIBaseURL != "" {
		t.Fatalf("api bases = %q %q, want both empty (same origin)", r.config.APIBaseURL, r.config.PlatformAPIBaseURL)
	}
}

func TestRuntimeConfig_FailsFastWhenARequiredVarIsMissing(t *testing.T) {
	for _, missing := range []string{"HYDRA_PUBLIC_URL", "HYDRA_CLIENT_ID", "REDIRECT_URI"} {
		t.Run(missing, func(t *testing.T) {
			dir := t.TempDir()
			configPath := filepath.Join(dir, "config.json")
			var env []string
			for _, e := range baselineEnv {
				if !strings.HasPrefix(e, "OPERATOR_CONSOLE_"+missing+"=") {
					env = append(env, e)
				}
			}
			cmd := exec.Command("sh", scriptPath)
			cmd.Env = append([]string{
				"OPERATOR_CONSOLE_CONFIG_JSON_PATH=" + configPath,
				"OPERATOR_CONSOLE_CSP_PATH=" + filepath.Join(dir, "csp.conf"),
			}, env...)
			if out, err := cmd.CombinedOutput(); err == nil {
				t.Fatalf("expected non-zero exit without %s\n%s", missing, out)
			}
			if _, err := os.Stat(configPath); err == nil {
				t.Fatal("config.json was written despite a missing required var")
			}
		})
	}
}

func TestRuntimeConfig_EscapesDoubleQuotesInValues(t *testing.T) {
	r := run(t, `OPERATOR_CONSOLE_RUNBOOK_URL=https://docs.example.com/a"b`)
	if r.err != nil {
		t.Fatalf("run: %v\n%s", r.err, r.out)
	}
	if r.config.RunbookURL != `https://docs.example.com/a"b` {
		t.Fatalf("runbookUrl = %q", r.config.RunbookURL)
	}
}

// The Console renders a monitoring link as an anchor, so only http(s) may reach
// it: a javascript: URL in the env var must stop the container, not become a link.
func TestRuntimeConfig_RejectsMonitoringURLsThatAreNotHTTP(t *testing.T) {
	for _, env := range []string{
		"OPERATOR_CONSOLE_GRAFANA_URL=javascript:alert(1)",
		"OPERATOR_CONSOLE_ALERTMANAGER_URL=//alertmanager.example.com",
		"OPERATOR_CONSOLE_RUNBOOK_URL=ftp://docs.example.com",
	} {
		if r := run(t, env); r.err == nil {
			t.Errorf("%s: expected failure, got config %s", env, r.configRaw)
		}
	}
}

// The Console keeps short-lived tokens in page memory, so the enforced CSP
// (ADR-0101) pins connect targets to the origin, Hydra and the two API bases.
func TestCSP_IsEnforcedAndRestrictsScript(t *testing.T) {
	r := run(t)
	if r.err != nil {
		t.Fatalf("run: %v\n%s", r.err, r.out)
	}
	if !strings.Contains(r.csp, "add_header Content-Security-Policy \"") || strings.Contains(r.csp, "Report-Only") {
		t.Errorf("csp must be enforced, not Report-Only: %s", r.csp)
	}
	for _, want := range []string{"script-src 'self'", "frame-ancestors 'none'", "connect-src 'self' https://hydra.example.com;"} {
		if !strings.Contains(r.csp, want) {
			t.Errorf("csp lacks %q: %s", want, r.csp)
		}
	}
}

func TestCSP_AddsTheAPIOriginsButNotSameOriginPaths(t *testing.T) {
	r := run(t,
		"OPERATOR_CONSOLE_API_BASE_URL=https://api.example.com",
		"OPERATOR_CONSOLE_PLATFORM_API_BASE_URL=/platform",
	)
	if r.err != nil {
		t.Fatalf("run: %v\n%s", r.err, r.out)
	}
	if !strings.Contains(r.csp, "connect-src 'self' https://hydra.example.com https://api.example.com;") {
		t.Errorf("csp = %s", r.csp)
	}
}

func TestCSP_RejectsOriginsThatAreNotPlainHTTPOrigins(t *testing.T) {
	for _, env := range []string{
		"OPERATOR_CONSOLE_PLATFORM_API_BASE_URL=ftp://platform.example.com",
		"OPERATOR_CONSOLE_API_BASE_URL=https://api.example.com;evil",
	} {
		if r := run(t, env); r.err == nil {
			t.Errorf("%s: expected failure", env)
		}
	}
}

// The URL the browser reaches Hydra at can differ from the issuer its ID
// tokens carry (Kind, split-horizon DNS): hydraIssuer is empty ("same as
// hydraPublicUrl") unless set.
func TestRuntimeConfig_HydraIssuerIsEmptyUnlessSet(t *testing.T) {
	if got := run(t); got.err != nil || got.config.HydraIssuer != "" {
		t.Fatalf("default hydraIssuer = %q (err=%v), want empty", got.config.HydraIssuer, got.err)
	}
	got := run(t, "OPERATOR_CONSOLE_HYDRA_ISSUER=https://hydra.internal:4444/")
	if got.err != nil || got.config.HydraIssuer != "https://hydra.internal:4444/" {
		t.Fatalf("hydraIssuer = %q (err=%v), want https://hydra.internal:4444/", got.config.HydraIssuer, got.err)
	}
}
