package build_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/build"
)

func TestPermissionSpecs_NotificationsReceiveIsReaderTier(t *testing.T) {
	// notification-worker's fan-out asks for "<source_service>.notifications.receive";
	// without this key in the catalog no one is ever resolved as a build.* recipient.
	var found bool
	for _, p := range build.PermissionSpecs {
		if p.Key == build.PermissionNotificationsReceive {
			found = true
			require.Equal(t, "build.notifications.receive", p.Key)
			require.Equal(t, rbac.TierReader, p.Tier)
		}
	}
	require.True(t, found, "build.notifications.receive must be in the catalog")
}
