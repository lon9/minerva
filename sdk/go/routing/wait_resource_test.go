package routing_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
)

type waitCustomDomainServer struct {
	routingv1.UnimplementedRoutingServiceServer
	statuses []*commonv1.ResourceStatus
	calls    atomic.Int32
}

func (s *waitCustomDomainServer) GetCustomDomain(context.Context, *routingv1.GetCustomDomainRequest) (*routingv1.CustomDomain, error) {
	i := min(int(s.calls.Add(1)), len(s.statuses)) - 1
	return &routingv1.CustomDomain{Status: s.statuses[i]}, nil
}

func TestWaitCustomDomain_PollsUntilThereIsNothingToWaitFor(t *testing.T) {
	progress := &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Provisioning"}
	ends := []*commonv1.ResourceStatus{
		{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE},
		{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED},
	}
	for _, end := range ends {
		// Arrange
		server := &waitCustomDomainServer{statuses: []*commonv1.ResourceStatus{progress, end}}
		client := newTestClient(t, server)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		// Act
		got, err := client.WaitCustomDomain(ctx, "p", "d", time.Millisecond)

		// Assert
		if err != nil || server.calls.Load() != 2 || got.GetStatus().GetReason() != end.GetReason() {
			t.Errorf("%v: status=%v calls=%d err=%v", end, got.GetStatus(), server.calls.Load(), err)
		}
	}
}
