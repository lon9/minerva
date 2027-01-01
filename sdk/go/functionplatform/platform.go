package functionplatform

import (
	"context"
	"iter"

	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// ListFunctionsAcrossProjects lazily iterates Functions of every Project on
// every workload cluster. An empty projectID means no Project filter. A cluster
// that cannot be reached surfaces as an error, never as a shorter list.
func (c *Client) ListFunctionsAcrossProjects(ctx context.Context, projectID string) iter.Seq2[*functionv1.FunctionSummary, error] {
	return paging.All(func(pageToken string) ([]*functionv1.FunctionSummary, string, error) {
		resp, err := c.admin.ListFunctionsAcrossProjects(ctx, &functionv1.ListFunctionsAcrossProjectsRequest{
			ProjectId: projectID,
			PageToken: pageToken,
		})
		if err != nil {
			return nil, "", err
		}
		return resp.Functions, resp.NextPageToken, nil
	})
}
