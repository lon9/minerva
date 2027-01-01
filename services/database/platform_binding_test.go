package database_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/caller/bindingtest"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	"github.com/lon9/minerva/proto/paas/database/v1/databasev1connect"
	"github.com/lon9/minerva/services/database"
)

// The callers come from the call sites (IMP-05): see PlatformBindingPolicy.
func TestPlatformBindingPolicy(t *testing.T) {
	bindingtest.Verify(t, database.PlatformBindingPolicy(), caller.Procedures(databasev1.File_paas_database_v1_database_platform_admin_proto.Services().ByName("DatabasePlatformAdminService")), map[string][]string{
		databasev1connect.DatabasePlatformAdminServiceListDatabasesAcrossProjectsProcedure: {caller.PlatformAutomation},
		databasev1connect.DatabasePlatformAdminServiceForceStopDatabaseProcedure:           {caller.PlatformAutomation},
	})
}
