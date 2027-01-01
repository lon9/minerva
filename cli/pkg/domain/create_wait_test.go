package domain_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/domain"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
)

type waitDomainServer struct {
	routingv1.UnimplementedRoutingServiceServer
	status *commonv1.ResourceStatus
}

func (s *waitDomainServer) CreateCustomDomain(context.Context, *routingv1.CreateCustomDomainRequest) (*routingv1.CustomDomain, error) {
	return &routingv1.CustomDomain{CustomDomainId: "d", Status: s.status}, nil
}

func (s *waitDomainServer) GetCustomDomain(context.Context, *routingv1.GetCustomDomainRequest) (*routingv1.CustomDomain, error) {
	return &routingv1.CustomDomain{CustomDomainId: "d", Status: s.status}, nil
}

func TestDomainsAdd_Wait(t *testing.T) {
	for _, tc := range []struct {
		phase   commonv1.ResourcePhase
		reason  string
		wantErr bool
	}{
		{commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "", false},
		{commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "Broken", true},
	} {
		// Arrange
		status := &commonv1.ResourceStatus{Phase: tc.phase, Reason: tc.reason}
		f, stdout := clitest.NewFactory(t, func(s *grpc.Server) { routingv1.RegisterRoutingServiceServer(s, &waitDomainServer{status: status}) })

		// Act
		err := clitest.Exec(t, clitest.NewRootCmd(domain.NewCommand(f)), stdout, "domains", "add", "a.example.com", "--project", "11111111-1111-1111-1111-111111111111", "--environment", "22222222-2222-2222-2222-222222222222", "--application", "44444444-4444-4444-4444-444444444444", "--wait")

		// Assert
		if (err != nil) != tc.wantErr {
			t.Errorf("%v %q: err = %v\noutput:\n%s", tc.phase, tc.reason, err, stdout.String())
		}
		if tc.wantErr && err != nil && !strings.Contains(err.Error(), "did not become ready") {
			t.Errorf("unexpected error: %v", err)
		}
	}
}
