// Package invoker is the body of the scheduled-call Pod (ADR-0110): it
// sends one HTTP request to a Function's in-cluster URL and succeeds only on a
// 2xx response. The CronJob that runs it owns the cron evaluation, concurrency
// and history, so nothing here keeps state.
package invoker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Environment variables the Orchestrator sets on the invoker container.
const (
	EnvURL            = "FUNCTION_INVOKE_URL"
	EnvMethod         = "FUNCTION_INVOKE_METHOD"
	EnvHeaders        = "FUNCTION_INVOKE_HEADERS"
	EnvBody           = "FUNCTION_INVOKE_BODY"
	EnvTimeoutSeconds = "FUNCTION_INVOKE_TIMEOUT_SECONDS"
)

// maxErrorBodyBytes bounds how much of a failing response ends up in the log.
const maxErrorBodyBytes = 512

var allowedMethods = map[string]bool{
	http.MethodGet: true, http.MethodPost: true, http.MethodPut: true, http.MethodPatch: true, http.MethodDelete: true,
}

// Config is one scheduled call.
type Config struct {
	URL     string
	Method  string
	Headers map[string]string
	Body    string
	Timeout time.Duration
}

// ConfigFromEnv reads and validates the call from the environment.
func ConfigFromEnv(getenv func(string) string) (Config, error) {
	cfg := Config{URL: getenv(EnvURL), Method: getenv(EnvMethod), Body: getenv(EnvBody)}
	u, err := url.Parse(cfg.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Config{}, fmt.Errorf("%s must be an http(s) URL", EnvURL)
	}
	if !allowedMethods[cfg.Method] {
		return Config{}, fmt.Errorf("%s %q is not one of GET, POST, PUT, PATCH, DELETE", EnvMethod, cfg.Method)
	}
	if raw := getenv(EnvHeaders); raw != "" {
		if err := json.Unmarshal([]byte(raw), &cfg.Headers); err != nil {
			return Config{}, fmt.Errorf("%s must be a JSON object of strings: %w", EnvHeaders, err)
		}
	}
	seconds, err := strconv.Atoi(getenv(EnvTimeoutSeconds))
	if err != nil || seconds <= 0 {
		return Config{}, fmt.Errorf("%s must be a positive number of seconds", EnvTimeoutSeconds)
	}
	cfg.Timeout = time.Duration(seconds) * time.Second
	return cfg, nil
}

// Run sends the request. A nil client gets one that does not follow redirects:
// a 3xx is a failed call, and following it would send the request somewhere the
// schedule never named.
func Run(ctx context.Context, cfg Config, client *http.Client) error {
	if client == nil {
		client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	var body io.Reader
	if cfg.Body != "" {
		body = strings.NewReader(cfg.Body)
	}
	req, err := http.NewRequestWithContext(ctx, cfg.Method, cfg.URL, body)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	for k, v := range cfg.Headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("call %s: %w", cfg.URL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBodyBytes))
		return nil
	}
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	return fmt.Errorf("call %s: %d %s: %s", cfg.URL, resp.StatusCode, http.StatusText(resp.StatusCode), strings.TrimSpace(string(snippet)))
}
