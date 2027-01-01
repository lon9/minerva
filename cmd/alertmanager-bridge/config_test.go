package main

import (
	"strings"
	"testing"
)

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func validEnv() map[string]string {
	return map[string]string{
		"ALERTMANAGER_BRIDGE_NOTIFICATION_PLATFORM_ADMIN_ADDR": "traefik-internal.traefik.svc:8001",
		"ALERTMANAGER_BRIDGE_HYDRA_TOKEN_URL":                  "http://hydra-public.hydra.svc:4444/oauth2/token",
		"ALERTMANAGER_BRIDGE_HYDRA_CLIENT_ID":                  "id",
		"ALERTMANAGER_BRIDGE_HYDRA_CLIENT_SECRET":              "secret",
		"ALERTMANAGER_BRIDGE_TOKEN":                            "tok",
	}
}

func TestLoadConfig_acceptsAValidEnvWithDefaults(t *testing.T) {
	cfg, err := loadConfig(envMap(validEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != defaultListenAddr || cfg.ShutdownTimeout != defaultShutdownTimeout {
		t.Errorf("defaults not applied: %+v", cfg)
	}
}

func TestLoadConfig_reportsEveryMissingRequiredVariable(t *testing.T) {
	_, err := loadConfig(envMap(map[string]string{}))
	if err == nil {
		t.Fatal("want an error")
	}
	for _, name := range []string{"NOTIFICATION_PLATFORM_ADMIN_ADDR", "HYDRA_TOKEN_URL", "HYDRA_CLIENT_ID", "HYDRA_CLIENT_SECRET", "TOKEN"} {
		if !strings.Contains(err.Error(), "ALERTMANAGER_BRIDGE_"+name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
}

func TestLoadConfig_rejectsMalformedValues(t *testing.T) {
	for name, override := range map[string][2]string{
		"url as grpc target": {"ALERTMANAGER_BRIDGE_NOTIFICATION_PLATFORM_ADMIN_ADDR", "http://x:1"},
		"token url scheme":   {"ALERTMANAGER_BRIDGE_HYDRA_TOKEN_URL", "hydra:4444"},
		"bad timeout":        {"ALERTMANAGER_BRIDGE_SHUTDOWN_TIMEOUT", "-1s"},
	} {
		t.Run(name, func(t *testing.T) {
			env := validEnv()
			env[override[0]] = override[1]
			if _, err := loadConfig(envMap(env)); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}
