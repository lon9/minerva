package audit_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/caller/bindingtest"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
	"github.com/lon9/minerva/proto/paas/audit/v1/auditv1connect"
	"github.com/lon9/minerva/services/audit"
)

// The callers come from the call sites (IMP-05): see PlatformBindingPolicy.
func TestPlatformBindingPolicy(t *testing.T) {
	bindingtest.Verify(t, audit.PlatformBindingPolicy(), caller.Procedures(auditv1.File_paas_audit_v1_audit_platform_proto.Services().ByName("AuditPlatformAdminService")), map[string][]string{
		auditv1connect.AuditPlatformAdminServiceListPlatformAuditEventsProcedure: {caller.PlatformAutomation},
		auditv1connect.AuditPlatformAdminServiceGetPlatformAuditEventProcedure:   {caller.PlatformAutomation},
		auditv1connect.AuditPlatformAdminServiceListArchiveBucketsProcedure:      {caller.PlatformAutomation},
	})
}
