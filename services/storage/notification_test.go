package storage_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/rbac"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/storage"
)

// captureNotifications stands in for *platformevents.Client so a test can
// assert on what the Server publishes without a notification-worker.
type captureNotifications struct {
	events []platformevents.Event
}

func (c *captureNotifications) Record(_ context.Context, e platformevents.Event) {
	c.events = append(c.events, e)
}

func deleteReq() *storagev1.DeleteBucketRequest {
	return withCaller(&storagev1.DeleteBucketRequest{ProjectId: testProject, BucketName: "assets"})
}

func restoreReq() *storagev1.RestoreBucketRequest {
	return withCaller(&storagev1.RestoreBucketRequest{ProjectId: testProject, BucketName: "assets"})
}

func TestServer_DeleteBucket_PublishesProjectScopedWarningWithBucketName(t *testing.T) {
	// Arrange
	rec := &captureNotifications{}
	s := storage.NewServer(&fakeBucketOps{b: sampleBucket()}, authztest.NewAllowAllPermissionChecker(), storage.WithNotificationRecorder(rec))

	// Act
	_, err := s.DeleteBucket(connecttest.WithRequest(t, context.Background(), deleteReq()))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []platformevents.Event{{
		EventType: "bucket.delete_requested",
		Scope:     platformevents.ScopeProject,
		Severity:  platformevents.SeverityWarning,
		ProjectID: testProject,
		Payload:   `{"bucket_name":"assets"}`,
	}}, rec.events)
}

func TestServer_RestoreBucket_PublishesProjectScopedInfoWithBucketName(t *testing.T) {
	// Arrange
	rec := &captureNotifications{}
	s := storage.NewServer(&fakeBucketOps{b: sampleBucket()}, authztest.NewAllowAllPermissionChecker(), storage.WithNotificationRecorder(rec))

	// Act
	_, err := s.RestoreBucket(connecttest.WithRequest(t, context.Background(), restoreReq()))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []platformevents.Event{{
		EventType: "bucket.restored",
		Scope:     platformevents.ScopeProject,
		Severity:  platformevents.SeverityInfo,
		ProjectID: testProject,
		Payload:   `{"bucket_name":"assets"}`,
	}}, rec.events)
}

func TestServer_DeleteAndRestoreBucket_PublishNothingWhenDeniedOrFailed(t *testing.T) {
	cases := map[string]*storage.Server{}
	rec := &captureNotifications{}
	cases["denied"] = storage.NewServer(&fakeBucketOps{b: sampleBucket()}, authztest.NewDenyAllPermissionChecker(), storage.WithNotificationRecorder(rec))
	cases["failed"] = storage.NewServer(&fakeBucketOps{err: errors.New("boom")}, authztest.NewAllowAllPermissionChecker(), storage.WithNotificationRecorder(rec))

	for name, s := range cases {
		t.Run(name, func(t *testing.T) {
			_, delErr := s.DeleteBucket(connecttest.WithRequest(t, context.Background(), deleteReq()))
			_, resErr := s.RestoreBucket(connecttest.WithRequest(t, context.Background(), restoreReq()))

			require.Error(t, delErr)
			require.Error(t, resErr)
			require.Empty(t, rec.events)
		})
	}
}

func TestServer_OtherBucketRPCs_PublishNoNotification(t *testing.T) {
	// Arrange: bucket.created and credential issuance are deliberately audit-only.
	rec := &captureNotifications{}
	s := storage.NewServer(&fakeBucketOps{b: sampleBucket()}, authztest.NewAllowAllPermissionChecker(), storage.WithNotificationRecorder(rec))

	// Act
	_, err := s.CreateBucket(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.CreateBucketRequest{ProjectId: testProject, Name: "assets"})))

	// Assert
	require.NoError(t, err)
	require.Empty(t, rec.events)
}

func TestServer_DeleteBucket_BoundsTheNameInTheNotificationPayload(t *testing.T) {
	// Arrange: an over-long name would push the event past platformevents'
	// per-event limit, which the client drops rather than resends.
	rec := &captureNotifications{}
	b := sampleBucket()
	b.Name = strings.Repeat("あ", 5000) // the cut must not split a rune
	s := storage.NewServer(&fakeBucketOps{b: b}, authztest.NewAllowAllPermissionChecker(), storage.WithNotificationRecorder(rec))

	// Act
	_, err := s.DeleteBucket(connecttest.WithRequest(t, context.Background(), deleteReq()))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	require.LessOrEqual(t, len(rec.events[0].Payload), 256+len(`{"bucket_name":""}`))
	require.True(t, strings.HasPrefix(rec.events[0].Payload, `{"bucket_name":"あ`))
}

func TestServer_WithNilNotificationRecorder_KeepsDiscarding(t *testing.T) {
	s := storage.NewServer(&fakeBucketOps{b: sampleBucket()}, authztest.NewAllowAllPermissionChecker(), storage.WithNotificationRecorder(nil))

	_, err := s.DeleteBucket(connecttest.WithRequest(t, context.Background(), deleteReq()))

	require.NoError(t, err)
}

func TestPermissionSpecs_NotificationsReceiveIsWriterTierAndNotAnRPCGuardKey(t *testing.T) {
	require.NotContains(t, storage.AllPermissionKeys, storage.PermissionNotificationsReceive)
	var found bool
	for _, p := range storage.PermissionSpecs {
		if p.Key == "storage.notifications.receive" {
			found = true
			require.Equal(t, rbac.TierWriter, p.Tier)
		}
	}
	require.True(t, found, "storage.notifications.receive must be in the catalog")
}
