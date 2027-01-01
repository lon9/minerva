package helm

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

// shutdownSequenceSeconds is the longest shutdown of an admin service that
// records audit events: 10s preStop + 20s drain + 10s audit flush + 5s telemetry (.env.example).
// The Kubernetes default of 30s is shorter, so the audit queue could be killed
// mid-flush on a rolling deploy.
const shutdownSequenceSeconds = 45

// auditRecordingDeployments are the Deployment templates of services that run
// the drain then flush a recorder (audit events, or notifications for
// notification-admin) before exiting, and of those with a drain of their own.
var auditRecordingDeployments = []string{
	"iam-authz/templates/deployment.yaml",
	"mcp-adapter/templates/deployment.yaml",
	"notification-worker/templates/deployment.yaml",
	"storage-controller/templates/deployment.yaml",
	"workload-auth/templates/deployment.yaml",
	"workspace-admin/templates/deployment.yaml",
	"ai-admin/templates/deployment.yaml",
	"secret-admin/templates/deployment.yaml",
	"manifest-admin/templates/deployment.yaml",
	"application-admin/templates/deployment.yaml",
	"application-webhook/templates/deployment.yaml",
	"build-admin/templates/deployment.yaml",
	"config-admin/templates/deployment.yaml",
	"database-admin/templates/deployment.yaml",
	"function/templates/admin-deployment.yaml",
	"iam-admin/templates/deployment.yaml",
	"kv-admin/templates/deployment.yaml",
	"metering-admin/templates/deployment.yaml",
	"notification-admin/templates/deployment.yaml",
	"organization-admin/templates/deployment.yaml",
	"project-admin/templates/deployment.yaml",
	"pubsub-admin/templates/deployment.yaml",
	"registry-admin/templates/deployment.yaml",
	"release-admin/templates/deployment.yaml",
	"routing-admin/templates/deployment.yaml",
	"storage-admin/templates/deployment.yaml",
	"workloadobs-admin/templates/deployment.yaml",
}

var graceRe = regexp.MustCompile(`(?m)^\s*terminationGracePeriodSeconds:\s*(\d+)\s*$`)

func TestAuditRecordingAdminsOutliveTheirShutdownSequence(t *testing.T) {
	for _, path := range auditRecordingDeployments {
		body, err := os.ReadFile(filepath.FromSlash(path))
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		m := graceRe.FindSubmatch(body)
		if m == nil {
			t.Errorf("%s: no terminationGracePeriodSeconds; the default 30s is shorter than the %ds shutdown sequence", path, shutdownSequenceSeconds)
			continue
		}
		if grace, _ := strconv.Atoi(string(m[1])); grace <= shutdownSequenceSeconds {
			t.Errorf("%s: terminationGracePeriodSeconds = %d, must exceed %ds", path, grace, shutdownSequenceSeconds)
		}
	}
}
