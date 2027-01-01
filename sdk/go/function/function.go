package function

import (
	"context"
	"iter"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateFunction creates a Function in the Environment named by req. It
// retries while the server answers UNAVAILABLE (the Environment's Namespace
// is not there yet) up to the configured attempts, then returns the last error.
func (c *Client) CreateFunction(ctx context.Context, req *functionv1.CreateFunctionRequest) (*functionv1.Function, error) {
	var lastErr error
	for attempt := 1; attempt <= c.createAttempts; attempt++ {
		fn, err := c.svc.CreateFunction(ctx, req)
		if status.Code(err) != codes.Unavailable {
			return fn, err
		}
		lastErr = err
		if attempt == c.createAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(c.createBackoff):
		}
	}
	return nil, lastErr
}

// GetFunction returns the Function identified by functionID.
func (c *Client) GetFunction(ctx context.Context, projectID, environmentID, functionID string) (*functionv1.Function, error) {
	return c.svc.GetFunction(ctx, &functionv1.GetFunctionRequest{ProjectId: projectID, EnvironmentId: environmentID, FunctionId: functionID})
}

// ListFunctions lazily iterates every Function in the Environment.
func (c *Client) ListFunctions(ctx context.Context, projectID, environmentID string) iter.Seq2[*functionv1.Function, error] {
	return paging.All(func(pageToken string) ([]*functionv1.Function, string, error) {
		resp, err := c.svc.ListFunctions(ctx, &functionv1.ListFunctionsRequest{ProjectId: projectID, EnvironmentId: environmentID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Functions, resp.NextPageToken, nil
	})
}

// UpdateFunction replaces the settings of the Function named by req as a whole.
func (c *Client) UpdateFunction(ctx context.Context, req *functionv1.UpdateFunctionRequest) (*functionv1.Function, error) {
	return c.svc.UpdateFunction(ctx, req)
}

// DeleteFunction permanently deletes the Function with its versions,
// schedules and public endpoint.
func (c *Client) DeleteFunction(ctx context.Context, projectID, environmentID, functionID string) error {
	_, err := c.svc.DeleteFunction(ctx, &functionv1.DeleteFunctionRequest{ProjectId: projectID, EnvironmentId: environmentID, FunctionId: functionID})
	return err
}

// CreateFunctionVersion creates an immutable FunctionVersion from a succeeded
// Build. It receives no traffic until ActivateFunctionVersion.
func (c *Client) CreateFunctionVersion(ctx context.Context, req *functionv1.CreateFunctionVersionRequest) (*functionv1.FunctionVersion, error) {
	return c.svc.CreateFunctionVersion(ctx, req)
}

// GetFunctionVersion returns the FunctionVersion identified by versionID.
func (c *Client) GetFunctionVersion(ctx context.Context, projectID, environmentID, versionID string) (*functionv1.FunctionVersion, error) {
	return c.svc.GetFunctionVersion(ctx, &functionv1.GetFunctionVersionRequest{ProjectId: projectID, EnvironmentId: environmentID, FunctionVersionId: versionID})
}

// ListFunctionVersions lazily iterates the Function's versions, newest first.
func (c *Client) ListFunctionVersions(ctx context.Context, projectID, environmentID, functionID string) iter.Seq2[*functionv1.FunctionVersion, error] {
	return paging.All(func(pageToken string) ([]*functionv1.FunctionVersion, string, error) {
		resp, err := c.svc.ListFunctionVersions(ctx, &functionv1.ListFunctionVersionsRequest{
			ProjectId: projectID, EnvironmentId: environmentID, FunctionId: functionID, PageToken: pageToken,
		})
		if err != nil {
			return nil, "", err
		}
		return resp.Versions, resp.NextPageToken, nil
	})
}

// ActivateFunctionVersion makes versionID the version the Function runs; both
// deploy and rollback. Idempotent.
func (c *Client) ActivateFunctionVersion(ctx context.Context, projectID, environmentID, functionID, versionID string) (*functionv1.Function, error) {
	return c.svc.ActivateFunctionVersion(ctx, &functionv1.ActivateFunctionVersionRequest{
		ProjectId: projectID, EnvironmentId: environmentID, FunctionId: functionID, FunctionVersionId: versionID,
	})
}

// DeployFunction starts building the source, creating a FunctionVersion and
// activating it. It returns at once with the build_id; follow the rollout with
// GetFunction and GetFunctionVersion.
func (c *Client) DeployFunction(ctx context.Context, req *functionv1.DeployFunctionRequest) (*functionv1.DeployFunctionResponse, error) {
	return c.svc.DeployFunction(ctx, req)
}

// GetFunctionSource returns the inline source files a version was deployed
// from. An empty versionID means the version the Function currently runs.
func (c *Client) GetFunctionSource(ctx context.Context, projectID, environmentID, functionID, versionID string) (*functionv1.GetFunctionSourceResponse, error) {
	return c.svc.GetFunctionSource(ctx, &functionv1.GetFunctionSourceRequest{
		ProjectId: projectID, EnvironmentId: environmentID, FunctionId: functionID, FunctionVersionId: versionID,
	})
}

// InvokeFunction calls a Function's public endpoint through the control
// plane, forwarding the caller's token (ADR-0113). It is the trial-run path
// the Web Console uses; scripts normally call the Function's URL directly.
func (c *Client) InvokeFunction(ctx context.Context, req *functionv1.InvokeFunctionRequest) (*functionv1.InvokeFunctionResponse, error) {
	return c.svc.InvokeFunction(ctx, req)
}
