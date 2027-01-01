package registry

import (
	"context"
	"iter"

	registryv1 "github.com/lon9/minerva/proto/paas/registry/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// ListRepositories iterates the Project's repository names in name order,
// relative to the Project (the Project id prefix is not included), fetching the
// server's pages as they are needed.
func (c *Client) ListRepositories(ctx context.Context, projectID string) iter.Seq2[string, error] {
	return paging.All(func(pageToken string) ([]string, string, error) {
		resp, err := c.svc.ListRepositories(ctx, &registryv1.ListRepositoriesRequest{ProjectId: projectID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Repositories, resp.NextPageToken, nil
	})
}

// ListTags iterates the tags of one repository, fetching pages as they are needed.
func (c *Client) ListTags(ctx context.Context, projectID, repository string) iter.Seq2[string, error] {
	return paging.All(func(pageToken string) ([]string, string, error) {
		resp, err := c.svc.ListTags(ctx, &registryv1.ListTagsRequest{ProjectId: projectID, RepositoryName: repository, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Tags, resp.NextPageToken, nil
	})
}

// DeleteRepository permanently deletes every tag of the repository and
// returns how many tags were deleted. Image data is reclaimed later by the
// registry's garbage collection.
func (c *Client) DeleteRepository(ctx context.Context, projectID, repository string) (int32, error) {
	resp, err := c.svc.DeleteRepository(ctx, &registryv1.DeleteRepositoryRequest{ProjectId: projectID, RepositoryName: repository})
	if err != nil {
		return 0, err
	}
	return resp.DeletedTagCount, nil
}

// DeleteTag permanently deletes one tag of the repository.
func (c *Client) DeleteTag(ctx context.Context, projectID, repository, tag string) error {
	_, err := c.svc.DeleteTag(ctx, &registryv1.DeleteTagRequest{ProjectId: projectID, RepositoryName: repository, TagName: tag})
	return err
}
