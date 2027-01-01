// Package webconsole holds the Web Console delivery container's Docker
// image assets (Dockerfile, nginx config, runtime-config entrypoint
// script) and a test that guards the entrypoint's config.json generation
// (ADR-0016: branding/config is injected at container start, not baked in
// at build time, so one distributed image works across deployments).
package webconsole

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type runtimeConfig struct {
	HydraPublicURL string `json:"hydraPublicUrl"`
	HydraIssuer    string `json:"hydraIssuer"`
	HydraClientID  string `json:"hydraClientId"`
	RedirectURI    string `json:"redirectUri"`
	APIBaseURL     string `json:"apiBaseUrl"`
	AppsPublicPort string `json:"appsPublicPort"`
}

const scriptPath = "docker-entrypoint.d/40-generate-runtime-config.sh"

// runEntrypoint runs the script with the given extra env vars layered onto
// a minimal required-vars baseline, writing config.json to a fresh temp
// dir, and returns its path plus the process's combined output for
// failure diagnostics.
func runEntrypoint(t *testing.T, extraEnv ...string) (string, []byte, error) {
	t.Helper()
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")

	cmd := exec.Command("sh", scriptPath)
	cmd.Env = append([]string{
		"WEB_CONSOLE_CONFIG_JSON_PATH=" + configPath,
	}, extraEnv...)
	out, err := cmd.CombinedOutput()
	return configPath, out, err
}

func TestGenerateRuntimeConfig_WritesAllFieldsFromEnvVars(t *testing.T) {
	configPath, out, err := runEntrypoint(t,
		"WEB_CONSOLE_HYDRA_PUBLIC_URL=https://hydra.example.com",
		"WEB_CONSOLE_HYDRA_CLIENT_ID=web-console",
		"WEB_CONSOLE_REDIRECT_URI=https://console.example.com/auth/callback",
		"WEB_CONSOLE_API_BASE_URL=https://api.example.com",
	)
	if err != nil {
		t.Fatalf("run entrypoint script: %v\noutput: %s", err, out)
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read generated config.json: %v", err)
	}
	var cfg runtimeConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal config.json: %v\ncontent: %s", err, data)
	}

	want := runtimeConfig{
		HydraPublicURL: "https://hydra.example.com",
		HydraClientID:  "web-console",
		RedirectURI:    "https://console.example.com/auth/callback",
		APIBaseURL:     "https://api.example.com",
	}
	if cfg != want {
		t.Fatalf("config.json = %+v, want %+v", cfg, want)
	}
}

// TestGenerateRuntimeConfig_APIBaseURLDefaultsToEmpty guards the
// same-origin default (design doc 4.1章): most deployments serve the SPA
// and API from the same Traefik origin, so this var should be optional.
func TestGenerateRuntimeConfig_APIBaseURLDefaultsToEmpty(t *testing.T) {
	configPath, out, err := runEntrypoint(t,
		"WEB_CONSOLE_HYDRA_PUBLIC_URL=https://hydra.example.com",
		"WEB_CONSOLE_HYDRA_CLIENT_ID=web-console",
		"WEB_CONSOLE_REDIRECT_URI=https://console.example.com/auth/callback",
	)
	if err != nil {
		t.Fatalf("run entrypoint script: %v\noutput: %s", err, out)
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read generated config.json: %v", err)
	}
	var cfg runtimeConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal config.json: %v\ncontent: %s", err, data)
	}
	if cfg.APIBaseURL != "" {
		t.Fatalf("apiBaseUrl = %q, want empty string when WEB_CONSOLE_API_BASE_URL is unset", cfg.APIBaseURL)
	}
}

// TestGenerateRuntimeConfig_FailsFastWhenARequiredVarIsMissing guards the
// fail-fast validation convention (coding-style: "validate at system
// boundaries", "fail fast with clear error messages"): a misconfigured
// deployment should refuse to start serving a broken config.json rather
// than silently writing one with an empty hydraPublicUrl/clientId/
// redirectUri, which would make login silently fail at runtime instead.
func TestGenerateRuntimeConfig_FailsFastWhenARequiredVarIsMissing(t *testing.T) {
	configPath, out, err := runEntrypoint(t,
		"WEB_CONSOLE_HYDRA_CLIENT_ID=web-console",
		"WEB_CONSOLE_REDIRECT_URI=https://console.example.com/auth/callback",
	)
	if err == nil {
		t.Fatalf("expected non-zero exit when WEB_CONSOLE_HYDRA_PUBLIC_URL is unset, got success\noutput: %s", out)
	}
	if _, statErr := os.Stat(configPath); statErr == nil {
		t.Fatal("config.json was written despite a missing required var")
	}
}

// TestGenerateRuntimeConfig_EscapesDoubleQuotesInValues guards against a
// malformed config.json when an operator's env var value happens to
// contain a double quote (e.g. a redirect URI query param): the script
// must produce valid JSON, not silently corrupt the file.
func TestGenerateRuntimeConfig_EscapesDoubleQuotesInValues(t *testing.T) {
	configPath, out, err := runEntrypoint(t,
		`WEB_CONSOLE_HYDRA_PUBLIC_URL=https://hydra.example.com`,
		`WEB_CONSOLE_HYDRA_CLIENT_ID=web-"console"`,
		`WEB_CONSOLE_REDIRECT_URI=https://console.example.com/auth/callback`,
	)
	if err != nil {
		t.Fatalf("run entrypoint script: %v\noutput: %s", err, out)
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read generated config.json: %v", err)
	}
	var cfg runtimeConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal config.json: %v\ncontent: %s", err, data)
	}
	if cfg.HydraClientID != `web-"console"` {
		t.Fatalf("hydraClientId = %q, want %q", cfg.HydraClientID, `web-"console"`)
	}
}

// The Console keeps short-lived S3 credentials in page memory (ADR-0101), so a
// Content-Security-Policy limits where script can load from and where it can
// send them. It is enforced: a normal session in a real browser showed no
// violation before the header was switched from Report-Only.

var baselineEnv = []string{
	"WEB_CONSOLE_HYDRA_PUBLIC_URL=https://hydra.example.com/public",
	"WEB_CONSOLE_HYDRA_CLIENT_ID=web-console",
	"WEB_CONSOLE_REDIRECT_URI=https://console.example.com/auth/callback",
}

func runEntrypointForCSP(t *testing.T, extraEnv ...string) (string, []byte, error) {
	t.Helper()
	cspPath := filepath.Join(t.TempDir(), "csp.conf")
	_, out, err := runEntrypoint(t, append(append([]string{"WEB_CONSOLE_CSP_PATH=" + cspPath}, baselineEnv...), extraEnv...)...)
	if err != nil {
		return "", out, err
	}
	data, readErr := os.ReadFile(cspPath)
	if readErr != nil {
		t.Fatalf("read generated csp file: %v", readErr)
	}
	return string(data), out, nil
}

func TestGenerateCSP_IsEnforcedAndNeverReportOnly(t *testing.T) {
	csp, out, err := runEntrypointForCSP(t)
	if err != nil {
		t.Fatalf("run entrypoint script: %v\noutput: %s", err, out)
	}

	if !strings.Contains(csp, "add_header Content-Security-Policy \"") {
		t.Fatalf("csp = %q, want an enforcing Content-Security-Policy header", csp)
	}
	if strings.Contains(csp, "Report-Only") {
		t.Fatalf("csp = %q must not be Report-Only", csp)
	}
}

func TestGenerateCSP_RestrictsScriptAndAllowsOnlyKnownConnectTargets(t *testing.T) {
	csp, out, err := runEntrypointForCSP(t,
		"WEB_CONSOLE_API_BASE_URL=https://api.example.com/v1",
		"WEB_CONSOLE_CSP_CONNECT_SRC_EXTRA=https://s3.example.com https://other.example.com:9000",
	)
	if err != nil {
		t.Fatalf("run entrypoint script: %v\noutput: %s", err, out)
	}

	for _, want := range []string{
		"default-src 'self'",
		"script-src 'self'",
		"object-src 'none'",
		"base-uri 'self'",
		"frame-ancestors 'none'",
		"connect-src 'self' https://hydra.example.com https://api.example.com https://s3.example.com https://other.example.com:9000;",
	} {
		if !strings.Contains(csp, want) {
			t.Errorf("csp = %q, want it to contain %q", csp, want)
		}
	}
	if strings.Contains(csp, "/public") || strings.Contains(csp, "/v1") {
		t.Errorf("csp = %q, want origins only (no URL paths)", csp)
	}
}

func TestGenerateCSP_ConnectSrcIsJustSelfAndHydraByDefault(t *testing.T) {
	csp, out, err := runEntrypointForCSP(t)
	if err != nil {
		t.Fatalf("run entrypoint script: %v\noutput: %s", err, out)
	}

	if !strings.Contains(csp, "connect-src 'self' https://hydra.example.com;") {
		t.Fatalf("csp = %q, want connect-src limited to self and Hydra", csp)
	}
}

// The value is written into an nginx directive, so anything that could end the
// directive or the string must be refused at startup.
func TestGenerateCSP_RejectsConnectSrcExtrasThatCouldInjectNginxConfig(t *testing.T) {
	for _, bad := range []string{
		`https://s3.example.com"; add_header X-Evil 1; "`,
		"https://s3.example.com;",
		"https://s3.example.com/path",
		"s3.example.com",
		"ftp://s3.example.com",
		"*",
		"https://*.example.com",
	} {
		_, out, err := runEntrypointForCSP(t, "WEB_CONSOLE_CSP_CONNECT_SRC_EXTRA="+bad)
		if err == nil {
			t.Errorf("extra %q was accepted, want the script to fail", bad)
			continue
		}
		if !strings.Contains(string(out), "WEB_CONSOLE_CSP_CONNECT_SRC_EXTRA") {
			t.Errorf("extra %q: output %q does not name the variable", bad, out)
		}
	}
}

func TestGenerateCSP_RelativeAPIBaseURLAddsNothingBecauseItIsSameOrigin(t *testing.T) {
	csp, out, err := runEntrypointForCSP(t, "WEB_CONSOLE_API_BASE_URL=/api")
	if err != nil {
		t.Fatalf("run entrypoint script: %v\noutput: %s", err, out)
	}

	if !strings.Contains(csp, "connect-src 'self' https://hydra.example.com;") {
		t.Fatalf("csp = %q, want connect-src limited to self and Hydra", csp)
	}
}

// Hydra's and the API's origins are written into the same nginx directive, so
// a value that is not a plain origin must stop the container, not reach nginx.
func TestGenerateCSP_RejectsHydraAndAPIURLsThatAreNotHTTPOrigins(t *testing.T) {
	for _, tc := range []struct{ name, env string }{
		{"hydra without scheme", "WEB_CONSOLE_HYDRA_PUBLIC_URL=hydra.example.com"},
		{"hydra with injected directive", `WEB_CONSOLE_HYDRA_PUBLIC_URL=https://hydra.example.com";add_header X-Evil 1;"`},
		{"api with injected directive", `WEB_CONSOLE_API_BASE_URL=https://api.example.com";x`},
		{"api that is neither relative nor http", "WEB_CONSOLE_API_BASE_URL=ftp://api.example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, out, err := runEntrypointForCSP(t, tc.env)
			if err == nil {
				t.Fatalf("%s was accepted, want the script to fail", tc.env)
			}
			if name := strings.SplitN(tc.env, "=", 2)[0]; !strings.Contains(string(out), name) {
				t.Fatalf("output %q does not name %s", out, name)
			}
		})
	}
}

// A wildcard must be reported as itself, not expanded into file names.
func TestGenerateCSP_ReportsAWildcardExtraVerbatim(t *testing.T) {
	_, out, err := runEntrypointForCSP(t, "WEB_CONSOLE_CSP_CONNECT_SRC_EXTRA=*")
	if err == nil {
		t.Fatal("wildcard extra was accepted")
	}
	if !strings.Contains(string(out), "'*'") {
		t.Fatalf("output %q does not quote the wildcard verbatim", out)
	}
}

// TestGenerateRuntimeConfig_HydraIssuerIsOptionalAndWrittenWhenSet guards the
// split between the URL the browser reaches Hydra at and the issuer its ID
// tokens carry: it is empty (meaning "same as hydraPublicUrl") unless set.
func TestGenerateRuntimeConfig_HydraIssuerIsOptionalAndWrittenWhenSet(t *testing.T) {
	base := []string{
		"WEB_CONSOLE_HYDRA_PUBLIC_URL=http://localhost:4444",
		"WEB_CONSOLE_HYDRA_CLIENT_ID=web-console",
		"WEB_CONSOLE_REDIRECT_URI=http://localhost:8000/auth/callback",
	}
	for name, tc := range map[string]struct {
		extra []string
		want  string
	}{
		"unset": {nil, ""},
		"set":   {[]string{"WEB_CONSOLE_HYDRA_ISSUER=https://hydra.internal:4444/"}, "https://hydra.internal:4444/"},
	} {
		t.Run(name, func(t *testing.T) {
			configPath, out, err := runEntrypoint(t, append(append([]string{}, base...), tc.extra...)...)
			if err != nil {
				t.Fatalf("run entrypoint script: %v\noutput: %s", err, out)
			}
			data, err := os.ReadFile(configPath)
			if err != nil {
				t.Fatalf("read generated config.json: %v", err)
			}
			var cfg runtimeConfig
			if err := json.Unmarshal(data, &cfg); err != nil {
				t.Fatalf("unmarshal config.json: %v\ncontent: %s", err, data)
			}
			if cfg.HydraIssuer != tc.want {
				t.Fatalf("hydraIssuer = %q, want %q", cfg.HydraIssuer, tc.want)
			}
		})
	}
}

// The Console appends this port to Application/Function URLs; empty means the
// standard 443, so it must be optional and must reject non-numeric values
// rather than write a port the SPA would silently ignore.
func TestGenerateRuntimeConfig_AppsPublicPort(t *testing.T) {
	base := []string{
		"WEB_CONSOLE_HYDRA_PUBLIC_URL=https://hydra.example.com",
		"WEB_CONSOLE_HYDRA_CLIENT_ID=web-console",
		"WEB_CONSOLE_REDIRECT_URI=https://console.example.com/auth/callback",
	}
	read := func(t *testing.T, extra ...string) (runtimeConfig, error) {
		t.Helper()
		path, out, err := runEntrypoint(t, append(append([]string{}, base...), extra...)...)
		if err != nil {
			return runtimeConfig{}, fmt.Errorf("%w: %s", err, out)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read config.json: %v", err)
		}
		var cfg runtimeConfig
		if err := json.Unmarshal(data, &cfg); err != nil {
			t.Fatalf("unmarshal config.json: %v\n%s", err, data)
		}
		return cfg, nil
	}

	t.Run("defaults to empty", func(t *testing.T) {
		cfg, err := read(t)
		if err != nil || cfg.AppsPublicPort != "" {
			t.Fatalf("appsPublicPort = %q, err = %v, want empty", cfg.AppsPublicPort, err)
		}
	})
	t.Run("is written when set", func(t *testing.T) {
		cfg, err := read(t, "WEB_CONSOLE_APPS_PUBLIC_PORT=8443")
		if err != nil || cfg.AppsPublicPort != "8443" {
			t.Fatalf("appsPublicPort = %q, err = %v, want 8443", cfg.AppsPublicPort, err)
		}
	})
	t.Run("rejects a non-numeric port", func(t *testing.T) {
		if _, err := read(t, "WEB_CONSOLE_APPS_PUBLIC_PORT=abc"); err == nil {
			t.Fatal("expected failure for a non-numeric port")
		}
	})
}
