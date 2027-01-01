package iam

import (
	"context"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// CreateWorkloadIdentityBinding lets the Application applicationID running in
// environmentID exchange its projected Kubernetes token for serviceAccountID's
// access token. The server derives the K8s subject itself and verifies that
// the Application belongs to projectID.
func (c *Client) CreateWorkloadIdentityBinding(ctx context.Context, projectID, serviceAccountID, environmentID, applicationID string) (*iamv1.WorkloadIdentityBinding, error) {
	return c.admin.CreateWorkloadIdentityBinding(ctx, &iamv1.CreateWorkloadIdentityBindingRequest{
		ProjectId:        projectID,
		ServiceAccountId: serviceAccountID,
		EnvironmentId:    environmentID,
		ApplicationId:    applicationID,
	})
}

// CreateFunctionWorkloadIdentityBinding is CreateWorkloadIdentityBinding for
// the Function functionID: the server verifies it belongs to projectID.
func (c *Client) CreateFunctionWorkloadIdentityBinding(ctx context.Context, projectID, serviceAccountID, environmentID, functionID string) (*iamv1.WorkloadIdentityBinding, error) {
	return c.admin.CreateWorkloadIdentityBinding(ctx, &iamv1.CreateWorkloadIdentityBindingRequest{
		ProjectId:        projectID,
		ServiceAccountId: serviceAccountID,
		EnvironmentId:    environmentID,
		FunctionId:       functionID,
	})
}

// CreateJobWorkloadIdentityBinding is CreateWorkloadIdentityBinding for the
// Job jobID: the server verifies it belongs to projectID. Every run of the Job
// then exchanges its projected token for serviceAccountID's access token.
func (c *Client) CreateJobWorkloadIdentityBinding(ctx context.Context, projectID, serviceAccountID, environmentID, jobID string) (*iamv1.WorkloadIdentityBinding, error) {
	return c.admin.CreateWorkloadIdentityBinding(ctx, &iamv1.CreateWorkloadIdentityBindingRequest{
		ProjectId:        projectID,
		ServiceAccountId: serviceAccountID,
		EnvironmentId:    environmentID,
		JobId:            jobID,
	})
}

// ListWorkloadIdentityBindings returns every binding of serviceAccountID in
// projectID, or every binding of the Project when serviceAccountID is empty.
func (c *Client) ListWorkloadIdentityBindings(ctx context.Context, projectID, serviceAccountID string) ([]*iamv1.WorkloadIdentityBinding, error) {
	resp, err := c.admin.ListWorkloadIdentityBindings(ctx, &iamv1.ListWorkloadIdentityBindingsRequest{ProjectId: projectID, ServiceAccountId: serviceAccountID})
	if err != nil {
		return nil, err
	}
	return resp.Bindings, nil
}

// DeleteWorkloadIdentityBinding removes the binding identified by bindingID.
func (c *Client) DeleteWorkloadIdentityBinding(ctx context.Context, bindingID string) error {
	_, err := c.admin.DeleteWorkloadIdentityBinding(ctx, &iamv1.DeleteWorkloadIdentityBindingRequest{WorkloadIdentityBindingId: bindingID})
	return err
}
