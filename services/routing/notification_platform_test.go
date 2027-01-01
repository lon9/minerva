package routing_test

import (
	"context"
	"sync"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/platformevents"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	"github.com/lon9/minerva/services/routing"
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

func TestPlatformServer_ForceRelease_NotifiesTheOwningProjectWithoutTheOperatorsReason(t *testing.T) {
	// Arrange
	rec := &captureNotifications{}
	s := routing.NewPlatformServer(&fakePlatformOps{view: sampleView()}, routing.WithPlatformNotifications(rec))

	// Act
	_, err := s.ForceReleaseCustomDomain(connecttest.WithRequest(t, context.Background(), platformReq(&routingv1.ForceReleaseCustomDomainRequest{CustomDomainId: testDomain, Reason: "abuse report #7"}, true)))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	e := rec.events[0]
	require.Equal(t, "custom_domain.force_released", e.EventType)
	require.Equal(t, platformevents.ScopeProject, e.Scope)
	require.Equal(t, platformevents.SeverityWarning, e.Severity)
	require.Equal(t, testProject, e.ProjectID)
	// The reason is the operator's internal note and stays in the audit log.
	require.JSONEq(t, `{"custom_domain_id":"`+testDomain+`","hostname":"www.example.com"}`, e.Payload)
}

func TestPlatformServer_ForceRelease_DoesNotNotifyWhenTheReleaseFails(t *testing.T) {
	// Arrange
	rec := &captureNotifications{}
	s := routing.NewPlatformServer(&fakePlatformOps{err: routing.ErrDomainNotFound}, routing.WithPlatformNotifications(rec))

	// Act
	_, err := s.ForceReleaseCustomDomain(connecttest.WithRequest(t, context.Background(), platformReq(&routingv1.ForceReleaseCustomDomainRequest{CustomDomainId: testDomain, Reason: "abuse"}, true)))

	// Assert
	require.Error(t, err)
	require.Empty(t, rec.events)
}
