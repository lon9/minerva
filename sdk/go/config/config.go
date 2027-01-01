package config

import (
	"context"
	"iter"

	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateConfigRevision creates the next immutable revision of the named
// config. The returned revision carries only the names and versions of the
// secrets it references, never a value.
func (c *Client) CreateConfigRevision(ctx context.Context, req *configv1.CreateConfigRevisionRequest) (*configv1.ConfigRevision, error) {
	return c.svc.CreateConfigRevision(ctx, req)
}

// GetConfigRevision returns the revision called name (<config_name>-<revision>).
func (c *Client) GetConfigRevision(ctx context.Context, projectID, environmentID, name string) (*configv1.ConfigRevision, error) {
	return c.svc.GetConfigRevision(ctx, &configv1.GetConfigRevisionRequest{
		ProjectId: projectID, EnvironmentId: environmentID, ConfigRevisionName: name,
	})
}

// ListConfigRevisions lazily iterates the revisions in the Environment. A
// non-empty configName restricts it to that config's revisions.
func (c *Client) ListConfigRevisions(ctx context.Context, projectID, environmentID, configName string) iter.Seq2[*configv1.ConfigRevision, error] {
	return paging.All(func(pageToken string) ([]*configv1.ConfigRevision, string, error) {
		resp, err := c.svc.ListConfigRevisions(ctx, &configv1.ListConfigRevisionsRequest{
			ProjectId: projectID, EnvironmentId: environmentID, ConfigName: configName, PageToken: pageToken,
		})
		if err != nil {
			return nil, "", err
		}
		return resp.ConfigRevisions, resp.NextPageToken, nil
	})
}

// DeleteConfigRevision permanently deletes one revision and its secret
// values. It fails with FAILED_PRECONDITION while a Release still references it.
func (c *Client) DeleteConfigRevision(ctx context.Context, projectID, environmentID, name string) error {
	_, err := c.svc.DeleteConfigRevision(ctx, &configv1.DeleteConfigRevisionRequest{
		ProjectId: projectID, EnvironmentId: environmentID, ConfigRevisionName: name,
	})
	return err
}
