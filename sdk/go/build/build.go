package build

import (
	"context"
	"errors"
	"io"
	"iter"
	"time"

	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	"github.com/lon9/minerva/sdk/go/internal/follow"
	"github.com/lon9/minerva/sdk/go/internal/paging"
	"github.com/lon9/minerva/sdk/go/internal/poll"
	"github.com/lon9/minerva/sdk/go/status"
)

// CreateSourceUpload issues a URL to upload local source with (HTTP PUT) and the reference to
// build it by, for a BuildSource of the same Project.
func (c *Client) CreateSourceUpload(ctx context.Context, req *buildv1.CreateSourceUploadRequest) (*buildv1.SourceUpload, error) {
	return c.svc.CreateSourceUpload(ctx, req)
}

// TriggerBuild starts a Build in the Environment named by req. Builds are
// immutable; to build again, trigger a new one.
func (c *Client) TriggerBuild(ctx context.Context, req *buildv1.TriggerBuildRequest) (*buildv1.Build, error) {
	return c.svc.TriggerBuild(ctx, req)
}

// GetBuild returns the Build identified by buildID.
func (c *Client) GetBuild(ctx context.Context, projectID, environmentID, buildID string) (*buildv1.Build, error) {
	return c.svc.GetBuild(ctx, &buildv1.GetBuildRequest{
		ProjectId: projectID, EnvironmentId: environmentID, BuildId: buildID,
	})
}

// CancelBuild asks the server to stop a PENDING or RUNNING Build. The request is
// asynchronous: read the Build again (or WaitBuild) to see it STOPPED/Cancelled.
// The server answers FAILED_PRECONDITION for a Build that already finished.
func (c *Client) CancelBuild(ctx context.Context, projectID, environmentID, buildID string) (*buildv1.Build, error) {
	return c.svc.CancelBuild(ctx, &buildv1.CancelBuildRequest{
		ProjectId: projectID, EnvironmentId: environmentID, BuildId: buildID,
	})
}

// GetBuildLogs returns the archived log of a finished Build. The server answers
// FAILED_PRECONDITION until the log has been archived.
func (c *Client) GetBuildLogs(ctx context.Context, projectID, environmentID, buildID string) ([]byte, error) {
	resp, err := c.svc.GetBuildLogs(ctx, &buildv1.GetBuildLogsRequest{
		ProjectId: projectID, EnvironmentId: environmentID, BuildId: buildID,
	})
	if err != nil {
		return nil, err
	}
	return []byte(resp.GetContent()), nil
}

// FollowBuildLogs streams a Build's log as it is written, in the shape GetBuildLogs
// returns it, and ends when the Build's containers have finished (ADR-0138). A
// finished Build streams its archived log. Ranging stops the stream: break out of
// the loop or cancel ctx. When the server ends the stream before the Build does
// (the access token expired), it is followed again and only new text is yielded.
func (c *Client) FollowBuildLogs(ctx context.Context, projectID, environmentID, buildID string) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()

		req := &buildv1.FollowBuildLogsRequest{ProjectId: projectID, EnvironmentId: environmentID, BuildId: buildID}
		yielded, stopped := 0, false
		err := follow.Run(ctx, func() (bool, error) {
			stream, err := c.svc.FollowBuildLogs(ctx, req)
			if err != nil {
				return false, err
			}
			// Every stream starts at the beginning of the log.
			skip, received := yielded, false
			for {
				msg, err := stream.Recv()
				if errors.Is(err, io.EOF) {
					return received, nil
				}
				if err != nil {
					return received, err
				}
				content := msg.GetContent()
				seen := min(skip, len(content))
				content, skip = content[seen:], skip-seen
				if content == "" && seen > 0 {
					continue
				}
				received = true
				yielded += len(content)
				if !yield(content, nil) {
					stopped = true
					return received, nil
				}
			}
		})
		if err != nil && !stopped {
			yield("", err)
		}
	}
}

// ListBuilds lazily iterates every Build in the Environment. A non-empty
// applicationID restricts the listing to Builds made for that Application.
func (c *Client) ListBuilds(ctx context.Context, projectID, environmentID, applicationID string) iter.Seq2[*buildv1.Build, error] {
	return paging.All(func(pageToken string) ([]*buildv1.Build, string, error) {
		resp, err := c.svc.ListBuilds(ctx, &buildv1.ListBuildsRequest{
			ProjectId: projectID, EnvironmentId: environmentID, ApplicationId: applicationID, PageToken: pageToken,
		})
		if err != nil {
			return nil, "", err
		}
		return resp.Builds, resp.NextPageToken, nil
	})
}

// WaitBuild polls the Build every interval (a default when not positive) until
// it is settled (AVAILABLE, FAILED or STOPPED, ADR-0136; STOPPED is a cancelled Build) and returns it. A FAILED Build
// is returned without an error; the caller decides what that means. It stops
// with ctx's error if ctx ends first.
func (c *Client) WaitBuild(ctx context.Context, projectID, environmentID, buildID string, interval time.Duration) (*buildv1.Build, error) {
	return poll.Until(ctx, interval,
		func(ctx context.Context) (*buildv1.Build, error) {
			return c.GetBuild(ctx, projectID, environmentID, buildID)
		},
		func(b *buildv1.Build) bool { return status.Settled(b.GetStatus()) })
}
