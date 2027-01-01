package main

import (
	"strings"
	"testing"
)

func TestLoadAuditConfig_isOffWithoutAWriterAddress(t *testing.T) {
	// Act
	cfg, err := loadAuditConfig(envFrom(map[string]string{}))

	// Assert
	if err != nil || cfg.WriterAddr != "" {
		t.Fatalf("cfg = %+v, err = %v; want audit off", cfg, err)
	}
}

func TestLoadAuditConfig_requiresEveryHydraVariableWhenOn(t *testing.T) {
	// Act
	_, err := loadAuditConfig(envFrom(map[string]string{"ORCHESTRATOR_AUDIT_WRITER_ADDR": "audit-writer:9096"}))

	// Assert
	if err == nil {
		t.Fatal("want an error naming the missing Hydra variables")
	}
	for _, name := range []string{"ORCHESTRATOR_HYDRA_TOKEN_URL", "ORCHESTRATOR_HYDRA_CLIENT_ID", "ORCHESTRATOR_HYDRA_CLIENT_SECRET"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
}

func TestLoadAuditConfig_defaultsTheSourceServiceAndChecksTheName(t *testing.T) {
	// Arrange
	env := map[string]string{
		"ORCHESTRATOR_AUDIT_WRITER_ADDR":   "audit-writer:9096",
		"ORCHESTRATOR_HYDRA_TOKEN_URL":     "http://hydra/oauth2/token",
		"ORCHESTRATOR_HYDRA_CLIENT_ID":     "id",
		"ORCHESTRATOR_HYDRA_CLIENT_SECRET": "secret",
	}

	// Act
	cfg, err := loadAuditConfig(envFrom(env))

	// Assert
	if err != nil || cfg.SourceService != "orchestrator" || cfg.ClientID != "id" {
		t.Fatalf("cfg = %+v, err = %v", cfg, err)
	}
	env["ORCHESTRATOR_AUDIT_SOURCE_SERVICE"] = "Not A Name"
	if _, err := loadAuditConfig(envFrom(env)); err == nil {
		t.Fatal("want an error for an invalid source service name (the writer refuses it)")
	}
}

func TestLoadAuditConfig_readsThePlatformCAFile(t *testing.T) {
	// Act
	cfg, err := loadAuditConfig(envFrom(map[string]string{"ORCHESTRATOR_PLATFORM_CA_FILE": "/etc/minerva/platform-ca/ca.crt"}))

	// Assert
	if err != nil || cfg.CAFile != "/etc/minerva/platform-ca/ca.crt" {
		t.Fatalf("cfg = %+v, err = %v; want the CA file", cfg, err)
	}
}
