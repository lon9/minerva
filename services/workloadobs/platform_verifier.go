package workloadobs

import (
	"context"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	workloadobsv1 "github.com/lon9/minerva/proto/paas/workloadobs/v1"
)

type applicationOwnershipClient interface {
	VerifyApplicationOwnership(ctx context.Context, in *applicationv1.VerifyApplicationOwnershipRequest, opts ...grpc.CallOption) (*applicationv1.VerifyApplicationOwnershipResponse, error)
	VerifyJobOwnership(ctx context.Context, in *applicationv1.VerifyJobOwnershipRequest, opts ...grpc.CallOption) (*applicationv1.VerifyJobOwnershipResponse, error)
}

type functionOwnershipClient interface {
	VerifyFunctionOwnership(ctx context.Context, in *functionv1.VerifyFunctionOwnershipRequest, opts ...grpc.CallOption) (*functionv1.VerifyFunctionOwnershipResponse, error)
}

// PlatformVerifier checks a workload's existence through the Application and
// Function services' internal Platform RPCs (IMP-40).
type PlatformVerifier struct {
	applications applicationOwnershipClient
	functions    functionOwnershipClient
}

func NewPlatformVerifier(applications applicationOwnershipClient, functions functionOwnershipClient) *PlatformVerifier {
	return &PlatformVerifier{applications: applications, functions: functions}
}

var _ WorkloadVerifier = (*PlatformVerifier)(nil)

func (v *PlatformVerifier) VerifyWorkload(ctx context.Context, projectID, environmentID string, kind workloadobsv1.WorkloadKind, workloadID string) error {
	var err error
	switch kind {
	case workloadobsv1.WorkloadKind_WORKLOAD_KIND_APPLICATION:
		_, err = v.applications.VerifyApplicationOwnership(ctx, &applicationv1.VerifyApplicationOwnershipRequest{
			ProjectId: projectID, EnvironmentId: environmentID, ApplicationId: workloadID,
		})
	case workloadobsv1.WorkloadKind_WORKLOAD_KIND_FUNCTION:
		_, err = v.functions.VerifyFunctionOwnership(ctx, &functionv1.VerifyFunctionOwnershipRequest{
			ProjectId: projectID, EnvironmentId: environmentID, FunctionId: workloadID,
		})
	case workloadobsv1.WorkloadKind_WORKLOAD_KIND_JOB:
		_, err = v.applications.VerifyJobOwnership(ctx, &applicationv1.VerifyJobOwnershipRequest{
			ProjectId: projectID, EnvironmentId: environmentID, JobId: workloadID,
		})
	default:
		return fmt.Errorf("%w: unsupported workload kind", ErrInvalidArgument)
	}
	switch status.Code(err) {
	case codes.OK:
		return nil
	case codes.NotFound, codes.InvalidArgument:
		// InvalidArgument is an id the owning service would never have issued.
		return ErrWorkloadNotFound
	default:
		return fmt.Errorf("workloadobs: verify workload: %w", err)
	}
}
