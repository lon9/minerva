package storage_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/caller/bindingtest"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/proto/paas/storage/v1/storagev1connect"
	"github.com/lon9/minerva/services/storage"
)

// The callers come from the call sites (IMP-05): see PlatformBindingPolicy.
func TestPlatformBindingPolicy(t *testing.T) {
	bindingtest.Verify(t, storage.PlatformBindingPolicy(), caller.Procedures(storagev1.File_paas_storage_v1_storage_platform_proto.Services().ByName("StoragePlatformAdminService")), map[string][]string{
		storagev1connect.StoragePlatformAdminServiceEnsureSystemBucketProcedure:         {caller.AnyService},
		storagev1connect.StoragePlatformAdminServiceGetSystemBucketCredentialsProcedure: {caller.AnyService},
		storagev1connect.StoragePlatformAdminServiceExpireSystemBucketPrefixProcedure:   {caller.AnyService},
		storagev1connect.StoragePlatformAdminServiceGetBucketReadCredentialsProcedure:   {caller.PlatformAutomation},
	})
}
