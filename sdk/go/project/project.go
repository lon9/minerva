package project

import (
	"context"
	"iter"

	"google.golang.org/protobuf/types/known/fieldmaskpb"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateProject creates a Project named name under organizationID. The
// caller must be a member of organizationID (ADR-0058 Decision 4).
func (c *Client) CreateProject(ctx context.Context, name, organizationID string) (*projectv1.Project, error) {
	return c.svc.CreateProject(ctx, &projectv1.CreateProjectRequest{Name: name, OrganizationId: organizationID})
}

// GetProject returns the Project identified by projectID.
func (c *Client) GetProject(ctx context.Context, projectID string) (*projectv1.Project, error) {
	return c.svc.GetProject(ctx, &projectv1.GetProjectRequest{ProjectId: projectID})
}

// ListProjects lazily iterates every Project.
func (c *Client) ListProjects(ctx context.Context) iter.Seq2[*projectv1.Project, error] {
	return paging.All(func(pageToken string) ([]*projectv1.Project, string, error) {
		resp, err := c.svc.ListProjects(ctx, &projectv1.ListProjectsRequest{PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Projects, resp.NextPageToken, nil
	})
}

// UpdateProject renames the ACTIVE Project identified by projectID and returns
// it. Only the name can change. It fails with FailedPrecondition for a Project
// pending deletion and InvalidArgument for an empty name. etag is the one read
// from the Project; a stale one fails with Aborted.
func (c *Client) UpdateProject(ctx context.Context, projectID, name, etag string) (*projectv1.Project, error) {
	return c.svc.UpdateProject(ctx, &projectv1.UpdateProjectRequest{
		ProjectId:  projectID,
		Resource:   &projectv1.Project{Name: name, Etag: etag},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
}

// DeleteProject deletes the Project identified by projectID.
func (c *Client) DeleteProject(ctx context.Context, projectID string) error {
	_, err := c.svc.DeleteProject(ctx, &projectv1.DeleteProjectRequest{ProjectId: projectID})
	return err
}

// UndeleteProject cancels a pending deletion of projectID during its grace
// period and returns the restored Project. It fails with FailedPrecondition
// once the grace period has ended.
func (c *Client) UndeleteProject(ctx context.Context, projectID string) (*projectv1.Project, error) {
	return c.svc.UndeleteProject(ctx, &projectv1.UndeleteProjectRequest{ProjectId: projectID})
}
