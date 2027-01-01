package admin

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

// functionPlatformClient is the subset of
// functionv1.FunctionPlatformServiceClient FunctionOwnershipClient needs.
type functionPlatformClient interface {
	VerifyFunctionOwnership(ctx context.Context, in *functionv1.VerifyFunctionOwnershipRequest, opts ...grpc.CallOption) (*functionv1.VerifyFunctionOwnershipResponse, error)
}

// FunctionOwnershipClient asks Function Service whether a Function belongs to a
// Project, over its internal FunctionPlatformService. cmd/iam-admin dials it as
// IAM's own trusted system service.
type FunctionOwnershipClient struct {
	client functionPlatformClient
}

func NewFunctionOwnershipClient(client functionPlatformClient) *FunctionOwnershipClient {
	return &FunctionOwnershipClient{client: client}
}

// VerifyFunctionOwnership returns the Project's workload cluster when the
// Function belongs to the Project and ErrFunctionNotOwned when Function Service
// says it does not exist there. Every other failure, including an outage, is
// returned as is so it can never be mistaken for either answer (fail closed).
func (c *FunctionOwnershipClient) VerifyFunctionOwnership(ctx context.Context, projectID, environmentID, functionID string) (string, error) {
	resp, err := c.client.VerifyFunctionOwnership(ctx, &functionv1.VerifyFunctionOwnershipRequest{
		ProjectId: projectID, EnvironmentId: environmentID, FunctionId: functionID,
	})
	switch status.Code(err) {
	case codes.OK:
		if resp.GetClusterId() == "" {
			return "", errors.New("admin: function service returned no cluster for the function")
		}
		return resp.GetClusterId(), nil
	case codes.NotFound, codes.InvalidArgument:
		// InvalidArgument is an id Function Service would never have issued.
		return "", ErrFunctionNotOwned
	default:
		return "", fmt.Errorf("admin: verify function ownership: %w", err)
	}
}
