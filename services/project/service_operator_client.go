package project

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/svcgraph"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

// iamTrustedSystemServiceClient is the subset of
// iamv1.IamPlatformAdminServiceClient IAMTrustedServiceEndpointResolver
// needs.
type iamTrustedSystemServiceClient interface {
	GetTrustedSystemServiceByName(ctx context.Context, in *iamv1.GetTrustedSystemServiceByNameRequest, opts ...grpc.CallOption) (*iamv1.TrustedSystemService, error)
}

// IAMTrustedServiceEndpointResolver implements TrustedServiceEndpointResolver
// via IAM Platform Admin's GetTrustedSystemServiceByName (ADR-0029/0030's
// "service name -> endpoint" registry).
type IAMTrustedServiceEndpointResolver struct {
	client iamTrustedSystemServiceClient
}

func NewIAMTrustedServiceEndpointResolver(client iamTrustedSystemServiceClient) *IAMTrustedServiceEndpointResolver {
	return &IAMTrustedServiceEndpointResolver{client: client}
}

func (r *IAMTrustedServiceEndpointResolver) ResolveEndpoint(ctx context.Context, serviceName string) (string, error) {
	trusted, err := r.client.GetTrustedSystemServiceByName(ctx, &iamv1.GetTrustedSystemServiceByNameRequest{ServiceName: serviceName})
	if err != nil {
		return "", fmt.Errorf("project: get trusted system service %q: %w", serviceName, err)
	}
	if trusted.GetOperatorEndpoint() == "" {
		return "", fmt.Errorf("project: service %q has no registered operator_endpoint", serviceName)
	}
	return trusted.GetOperatorEndpoint(), nil
}

// ServiceOperatorDialer builds a plain-gRPC ServiceOperatorServiceClient for
// endpoint, dialed dynamically per EnableService call - mirrors
// services/iam/admin's identically-shaped ServiceOperatorDialer.
type ServiceOperatorDialer func(endpoint string) (serviceoperatorv1.ServiceOperatorServiceClient, error)

// GRPCServiceOperatorNotifier implements ServiceOperatorNotifier by dialing
// endpoint fresh per call (ADR-0030) - unlike IAMOwnerGranter's single fixed
// IAM client, the target here varies per service_name/call, so there is no
// single connection to hold at construction time.
type GRPCServiceOperatorNotifier struct {
	dial ServiceOperatorDialer
}

func NewGRPCServiceOperatorNotifier(dial ServiceOperatorDialer) *GRPCServiceOperatorNotifier {
	return &GRPCServiceOperatorNotifier{dial: dial}
}

func (n *GRPCServiceOperatorNotifier) NotifyProjectServiceEnabled(ctx context.Context, endpoint, projectID string) error {
	client, err := n.dial(endpoint)
	if err != nil {
		return fmt.Errorf("project: dial service operator %s: %w", endpoint, err)
	}
	if _, err := client.OnProjectServiceEnabled(ctx, &serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: projectID}); err != nil {
		return fmt.Errorf("project: notify OnProjectServiceEnabled: %w", err)
	}
	return nil
}

// NotifyEnvironmentDeleted implements EnvironmentDeletedNotifier (ADR-0068).
func (n *GRPCServiceOperatorNotifier) NotifyEnvironmentDeleted(ctx context.Context, endpoint, environmentID, projectID, clusterID string) error {
	client, err := n.dial(endpoint)
	if err != nil {
		return fmt.Errorf("project: dial service operator %s: %w", endpoint, err)
	}
	if _, err := client.OnEnvironmentDeleted(ctx, &serviceoperatorv1.OnEnvironmentDeletedRequest{EnvironmentId: environmentID, ProjectId: projectID, ClusterId: clusterID}); err != nil {
		switch status.Code(err) {
		case codes.FailedPrecondition:
			return &DeletionRefusedError{Reason: status.Convert(err).Message()}
		case codes.Unavailable, codes.DeadlineExceeded:
			return fmt.Errorf("%w: call OnEnvironmentDeleted: %w", ErrEnvironmentCleanupUnavailable, err)
		}
		return fmt.Errorf("project: call OnEnvironmentDeleted: %w", err)
	}
	return nil
}

// NotifyTaskClosed implements TaskClosedNotifier (ADR-0157).
func (n *GRPCServiceOperatorNotifier) NotifyTaskClosed(ctx context.Context, endpoint, projectID, taskID, clusterID string) (bool, error) {
	client, err := n.dial(endpoint)
	if err != nil {
		return false, fmt.Errorf("project: dial service operator %s: %w", endpoint, err)
	}
	resp, err := client.OnTaskClosed(ctx, &serviceoperatorv1.OnTaskClosedRequest{ProjectId: projectID, TaskId: taskID, ClusterId: clusterID})
	if err != nil {
		return false, fmt.Errorf("project: call OnTaskClosed: %w", err)
	}
	switch resp.GetStatus() {
	case serviceoperatorv1.OnTaskClosedResponse_STATUS_DONE:
		return true, nil
	case serviceoperatorv1.OnTaskClosedResponse_STATUS_IN_PROGRESS:
		return false, nil
	case serviceoperatorv1.OnTaskClosedResponse_STATUS_FAILED:
		return false, &DeletionRefusedError{Reason: resp.GetReason()}
	default:
		return false, errors.New("project: OnTaskClosed returned an unspecified status")
	}
}

// OnProjectDeleted implements ProjectDeleter (ADR-0075 Decision 3): it calls
// the service's idempotent OnProjectDeleted at endpoint. An unspecified status
// is treated as a failure so a service that answers nothing meaningful can
// never be mistaken for having finished.
func (n *GRPCServiceOperatorNotifier) OnProjectDeleted(ctx context.Context, endpoint, projectID, clusterID string) (DeletionResult, error) {
	client, err := n.dial(endpoint)
	if err != nil {
		return DeletionResult{}, fmt.Errorf("project: dial service operator %s: %w", endpoint, err)
	}
	resp, err := client.OnProjectDeleted(ctx, &serviceoperatorv1.OnProjectDeletedRequest{ProjectId: projectID, ClusterId: clusterID})
	if err != nil {
		return DeletionResult{}, fmt.Errorf("project: call OnProjectDeleted: %w", err)
	}
	switch resp.GetStatus() {
	case serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE:
		return DeletionResult{Status: DeletionDone}, nil
	case serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS:
		return DeletionResult{Status: DeletionInProgress}, nil
	case serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED:
		return DeletionResult{Status: DeletionFailed, Reason: resp.GetReason()}, nil
	default:
		return DeletionResult{Status: DeletionFailed, Reason: "service returned an unspecified status"}, nil
	}
}

// iamRegistryClient is the subset of iamv1.IamPlatformAdminServiceClient
// IAMServiceRegistry needs.
type iamRegistryClient interface {
	ListRegisteredServices(ctx context.Context, in *iamv1.ListRegisteredServicesRequest, opts ...grpc.CallOption) (*iamv1.ListRegisteredServicesResponse, error)
}

// IAMServiceRegistry implements ServiceRegistry via IAM Platform Admin's
// ListRegisteredServices (ADR-0075).
type IAMServiceRegistry struct {
	client iamRegistryClient
}

func NewIAMServiceRegistry(client iamRegistryClient) *IAMServiceRegistry {
	return &IAMServiceRegistry{client: client}
}

func (r *IAMServiceRegistry) ListRegisteredServices(ctx context.Context) ([]RegisteredService, error) {
	resp, err := r.client.ListRegisteredServices(ctx, &iamv1.ListRegisteredServicesRequest{})
	if err != nil {
		return nil, fmt.Errorf("project: list registered services: %w", err)
	}
	services := make([]RegisteredService, len(resp.GetServices()))
	for i, s := range resp.GetServices() {
		lifecycle := s.GetLifecycle()
		services[i] = RegisteredService{
			Name:                   s.GetServiceName(),
			Endpoint:               s.GetOperatorEndpoint(),
			OptIn:                  lifecycle.GetEnablement() == serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
			Description:            lifecycle.GetDescription(),
			HandlesProjectDeletion: lifecycle.GetHandlesProjectDeletion(),
		}
		for _, d := range lifecycle.GetDependsOn() {
			kind := svcgraph.Hard
			switch d.GetKind() {
			case serviceoperatorv1.ServiceDependency_KIND_SOFT:
				kind = svcgraph.Soft
			case serviceoperatorv1.ServiceDependency_KIND_CLEANUP:
				kind = svcgraph.Cleanup
			}
			services[i].DependsOn = append(services[i].DependsOn, svcgraph.Edge{To: d.GetServiceName(), Kind: kind})
		}
	}
	return services, nil
}
