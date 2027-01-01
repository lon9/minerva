package main

import (
	"fmt"
	"strings"

	"github.com/lon9/minerva/pkg/auditlog"
)

// defaultAuditSourceService is the source_service the Orchestrator sends. Its
// ServiceAccount is registered in the service group `orchestrator` with no service
// name, and audit-writer attributes such a sender to the group (services/audit/auth.go).
const defaultAuditSourceService = "orchestrator"

// loadAuditConfig reads how the Orchestrator sends audit events (DES-10, IMP-70).
// With no ORCHESTRATOR_AUDIT_WRITER_ADDR recording is off. The Hydra client is the one
// the deploy notifications already use: a trusted system ServiceAccount gets every
// ingest audience, so no second client is registered.
func loadAuditConfig(getenv func(string) string) (auditlog.SenderConfig, error) {
	source := getenv("ORCHESTRATOR_AUDIT_SOURCE_SERVICE")
	if source == "" {
		source = defaultAuditSourceService
	}
	hydraVars := []string{"ORCHESTRATOR_HYDRA_TOKEN_URL", "ORCHESTRATOR_HYDRA_CLIENT_ID", "ORCHESTRATOR_HYDRA_CLIENT_SECRET"}
	cfg := auditlog.SenderConfig{
		WriterAddr:    getenv("ORCHESTRATOR_AUDIT_WRITER_ADDR"),
		SourceService: source,
		TokenURL:      getenv(hydraVars[0]),
		ClientID:      getenv(hydraVars[1]),
		ClientSecret:  getenv(hydraVars[2]),
		CAFile:        getenv("ORCHESTRATOR_PLATFORM_CA_FILE"),
	}
	if cfg.WriterAddr == "" {
		return cfg, nil
	}
	var missing []string
	for _, name := range hydraVars {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return auditlog.SenderConfig{}, fmt.Errorf("ORCHESTRATOR_AUDIT_WRITER_ADDR is set, so these env vars are required too: %s", strings.Join(missing, ", "))
	}
	if !auditlog.ValidSourceService(cfg.SourceService) {
		return auditlog.SenderConfig{}, fmt.Errorf("ORCHESTRATOR_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen (the writer refuses any other name)", cfg.SourceService)
	}
	return cfg, nil
}
