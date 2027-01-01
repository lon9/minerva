package application

import (
	"context"
	"iter"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateVolume creates a Volume in the Environment named by req. Like CreateApplication it
// retries UNAVAILABLE (Namespace not created yet).
func (c *Client) CreateVolume(ctx context.Context, req *applicationv1.CreateVolumeRequest) (*applicationv1.Volume, error) {
	return createRetryingUnavailable(ctx, c, func() (*applicationv1.Volume, error) { return c.volumes.CreateVolume(ctx, req) })
}

// GetVolume returns the Volume identified by volumeID.
func (c *Client) GetVolume(ctx context.Context, projectID, environmentID, volumeID string) (*applicationv1.Volume, error) {
	return c.volumes.GetVolume(ctx, &applicationv1.GetVolumeRequest{ProjectId: projectID, EnvironmentId: environmentID, VolumeId: volumeID})
}

// ListVolumes lazily iterates every Volume in the Environment.
func (c *Client) ListVolumes(ctx context.Context, projectID, environmentID string) iter.Seq2[*applicationv1.Volume, error] {
	return paging.All(func(pageToken string) ([]*applicationv1.Volume, string, error) {
		resp, err := c.volumes.ListVolumes(ctx, &applicationv1.ListVolumesRequest{ProjectId: projectID, EnvironmentId: environmentID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Volumes, resp.NextPageToken, nil
	})
}

// UpdateVolume changes only the fields named in req.UpdateMask, taken from req.Resource.
func (c *Client) UpdateVolume(ctx context.Context, req *applicationv1.UpdateVolumeRequest) (*applicationv1.Volume, error) {
	return c.volumes.UpdateVolume(ctx, req)
}

// DeleteVolume permanently deletes the Volume and the data on it.
func (c *Client) DeleteVolume(ctx context.Context, projectID, environmentID, volumeID string) error {
	_, err := c.volumes.DeleteVolume(ctx, &applicationv1.DeleteVolumeRequest{ProjectId: projectID, EnvironmentId: environmentID, VolumeId: volumeID})
	return err
}
