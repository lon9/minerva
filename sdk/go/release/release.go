package release

import (
	"context"
	"iter"
	"time"

	releasev1 "github.com/lon9/minerva/proto/paas/release/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
	"github.com/lon9/minerva/sdk/go/internal/poll"
	"github.com/lon9/minerva/sdk/go/status"
)

// CreateRelease records a new Release of an Application from a succeeded
// Build. Releases are immutable; to change one, create another.
func (c *Client) CreateRelease(ctx context.Context, req *releasev1.CreateReleaseRequest) (*releasev1.Release, error) {
	return c.svc.CreateRelease(ctx, req)
}

// GetRelease returns the Release identified by releaseID.
func (c *Client) GetRelease(ctx context.Context, projectID, environmentID, releaseID string) (*releasev1.Release, error) {
	return c.svc.GetRelease(ctx, &releasev1.GetReleaseRequest{
		ProjectId: projectID, EnvironmentId: environmentID, ReleaseId: releaseID,
	})
}

// ListReleases lazily iterates every Release of the Application.
func (c *Client) ListReleases(ctx context.Context, projectID, environmentID, applicationID string) iter.Seq2[*releasev1.Release, error] {
	return paging.All(func(pageToken string) ([]*releasev1.Release, string, error) {
		resp, err := c.svc.ListReleases(ctx, &releasev1.ListReleasesRequest{
			ProjectId: projectID, EnvironmentId: environmentID, ApplicationId: applicationID, PageToken: pageToken,
		})
		if err != nil {
			return nil, "", err
		}
		return resp.Releases, resp.NextPageToken, nil
	})
}

// PromoteRelease makes a never-activated Release the Application's active one.
func (c *Client) PromoteRelease(ctx context.Context, projectID, environmentID, releaseID string) (*releasev1.Release, error) {
	return c.svc.PromoteRelease(ctx, &releasev1.PromoteReleaseRequest{
		ProjectId: projectID, EnvironmentId: environmentID, ReleaseId: releaseID,
	})
}

// RollbackRelease makes a previously active (superseded) Release active again.
func (c *Client) RollbackRelease(ctx context.Context, projectID, environmentID, releaseID string) (*releasev1.Release, error) {
	return c.svc.RollbackRelease(ctx, &releasev1.RollbackReleaseRequest{
		ProjectId: projectID, EnvironmentId: environmentID, ReleaseId: releaseID,
	})
}

// WaitRelease polls the Release every interval (a default when not positive)
// until it is settled (AVAILABLE, FAILED or STOPPED, ADR-0136). A
// Release that is still IN_PROGRESS/AwaitingPromotion has not been promoted, so call this after
// PromoteRelease. The Release is returned without an error even when it
// FAILED; the caller decides what that means. It also returns while the
// Release is IN_PROGRESS for a reason only the user can fix (status.Blocked,
// e.g. NonRootRequired), since waiting longer cannot help. It stops with ctx's error if ctx
// ends first.
func (c *Client) WaitRelease(ctx context.Context, projectID, environmentID, releaseID string, interval time.Duration) (*releasev1.Release, error) {
	return poll.Until(ctx, interval,
		func(ctx context.Context) (*releasev1.Release, error) {
			return c.GetRelease(ctx, projectID, environmentID, releaseID)
		},
		func(r *releasev1.Release) bool { return status.Settled(r.GetStatus()) || status.Blocked(r.GetStatus()) })
}
