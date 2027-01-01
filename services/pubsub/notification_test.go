package pubsub_test

import (
	"context"
	"sync"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/platformevents"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/services/pubsub"
)

type captureNotifications struct {
	mu     sync.Mutex
	events []platformevents.Event
}

func (c *captureNotifications) Record(_ context.Context, e platformevents.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
}

func TestPlatformServer_SuspendAndResume_NotifyTheOwningProjectWithoutTheOperatorsReason(t *testing.T) {
	// Arrange
	ctx := context.Background()
	rec := &captureNotifications{}
	s := pubsub.NewPlatformServer(&fakePlatformOps{}, pubsub.WithPlatformNotifications(rec))

	// Act
	_, errSuspend := s.SuspendAccount(connecttest.WithRequest(t, ctx, platformReq(&pubsubv1.SuspendAccountRequest{ProjectId: testProject, Reason: "abuse #7"}, true)))
	_, errResume := s.ResumeAccount(connecttest.WithRequest(t, ctx, platformReq(&pubsubv1.ResumeAccountRequest{ProjectId: testProject}, true)))

	// Assert
	require.NoError(t, errSuspend)
	require.NoError(t, errResume)
	require.Len(t, rec.events, 2)
	require.Equal(t, "account.suspended", rec.events[0].EventType)
	require.Equal(t, platformevents.SeverityWarning, rec.events[0].Severity)
	require.Equal(t, "account.resumed", rec.events[1].EventType)
	require.Equal(t, platformevents.SeverityInfo, rec.events[1].Severity)
	for _, e := range rec.events {
		require.Equal(t, platformevents.ScopeProject, e.Scope)
		require.Equal(t, testProject, e.ProjectID)
		// The reason is the operator's internal note and stays in the audit log.
		require.NotContains(t, e.Payload, "abuse")
	}
}

func TestPlatformServer_SuspendAndResume_DoNotNotifyWhenRejected(t *testing.T) {
	// Arrange
	rec := &captureNotifications{}
	s := pubsub.NewPlatformServer(&fakePlatformOps{err: pubsub.ErrNotFound}, pubsub.WithPlatformNotifications(rec))

	// Act
	_, errSuspend := s.SuspendAccount(connecttest.WithRequest(t, context.Background(), platformReq(&pubsubv1.SuspendAccountRequest{ProjectId: testProject, Reason: "x"}, true)))
	_, errUntrusted := s.ResumeAccount(connecttest.WithRequest(t, context.Background(), platformReq(&pubsubv1.ResumeAccountRequest{ProjectId: testProject}, false)))

	// Assert
	require.Error(t, errSuspend)
	require.Error(t, errUntrusted)
	require.Empty(t, rec.events)
}
