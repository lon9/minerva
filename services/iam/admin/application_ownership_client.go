package admin

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

// applicationPlatformClient is the subset of
// applicationv1.ApplicationPlatformServiceClient ApplicationOwnershipClient needs.
type applicationPlatformClient interface {
	VerifyApplicationOwnership(ctx context.Context, in *applicationv1.VerifyApplicationOwnershipRequest, opts ...grpc.CallOption) (*applicationv1.VerifyApplicationOwnershipResponse, error)
	VerifyJobOwnership(ctx context.Context, in *applicationv1.VerifyJobOwnershipRequest, opts ...grpc.CallOption) (*applicationv1.VerifyJobOwnershipResponse, error)
}

// ApplicationOwnershipClient asks Application Service whether an Application
// or a Job belongs to a Project, over its internal ApplicationPlatformService.
// cmd/iam-admin dials it as IAM's own trusted system service.
type ApplicationOwnershipClient struct {
	client applicationPlatformClient
}

func NewApplicationOwnershipClient(client applicationPlatformClient) *ApplicationOwnershipClient {
	return &ApplicationOwnershipClient{client: client}
}

// VerifyApplicationOwnership returns the Project's workload cluster when the
// Application belongs to the Project and ErrApplicationNotOwned when
// Application Service says it does not exist there. Every other failure,
// including an outage, is returned as is so it can never be mistaken for
// either answer (fail closed).
func (c *ApplicationOwnershipClient) VerifyApplicationOwnership(ctx context.Context, projectID, environmentID, applicationID string) (string, error) {
	resp, err := c.client.VerifyApplicationOwnership(ctx, &applicationv1.VerifyApplicationOwnershipRequest{
		ProjectId: projectID, EnvironmentId: environmentID, ApplicationId: applicationID,
	})
	switch status.Code(err) {
	case codes.OK:
		if resp.GetClusterId() == "" {
			return "", errors.New("admin: application service returned no cluster for the application")
		}
		return resp.GetClusterId(), nil
	case codes.NotFound, codes.InvalidArgument:
		// InvalidArgument is an id Application Service would never have issued.
		return "", ErrApplicationNotOwned
	default:
		return "", fmt.Errorf("admin: verify application ownership: %w", err)
	}
}

// VerifyJobOwnership is VerifyApplicationOwnership for Jobs: the Project's
// workload cluster when the Job belongs to the Project, ErrJobNotOwned when
// Application Service says it does not exist there, and any other failure as is
// (fail closed).
func (c *ApplicationOwnershipClient) VerifyJobOwnership(ctx context.Context, projectID, environmentID, jobID string) (string, error) {
	resp, err := c.client.VerifyJobOwnership(ctx, &applicationv1.VerifyJobOwnershipRequest{
		ProjectId: projectID, EnvironmentId: environmentID, JobId: jobID,
	})
	switch status.Code(err) {
	case codes.OK:
		if resp.GetClusterId() == "" {
			return "", errors.New("admin: application service returned no cluster for the job")
		}
		return resp.GetClusterId(), nil
	case codes.NotFound, codes.InvalidArgument:
		// InvalidArgument is an id Application Service would never have issued.
		return "", ErrJobNotOwned
	default:
		return "", fmt.Errorf("admin: verify job ownership: %w", err)
	}
}
