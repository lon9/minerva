package iam

import (
	"context"
	"iter"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateGroup creates a Group owned by projectID.
func (c *Client) CreateGroup(ctx context.Context, projectID, name string) (*iamv1.Group, error) {
	return c.admin.CreateGroup(ctx, &iamv1.CreateGroupRequest{ProjectId: projectID, Name: name})
}

// GetGroup returns the Group identified by groupID.
func (c *Client) GetGroup(ctx context.Context, groupID string) (*iamv1.Group, error) {
	return c.admin.GetGroup(ctx, &iamv1.GetGroupRequest{GroupId: groupID})
}

// ListGroups lazily iterates every Group owned by projectID.
func (c *Client) ListGroups(ctx context.Context, projectID string) iter.Seq2[*iamv1.Group, error] {
	return paging.All(func(pageToken string) ([]*iamv1.Group, string, error) {
		resp, err := c.admin.ListGroups(ctx, &iamv1.ListGroupsRequest{ProjectId: projectID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Groups, resp.NextPageToken, nil
	})
}

// DeleteGroup deletes the Group identified by groupID.
func (c *Client) DeleteGroup(ctx context.Context, groupID string) error {
	_, err := c.admin.DeleteGroup(ctx, &iamv1.DeleteGroupRequest{GroupId: groupID})
	return err
}

// AddGroupMember adds member (a User, ServiceAccount, or Group principal)
// to the Group identified by groupID.
func (c *Client) AddGroupMember(ctx context.Context, groupID string, member *iamv1.Principal) error {
	_, err := c.admin.AddGroupMember(ctx, &iamv1.AddGroupMemberRequest{GroupId: groupID, Member: member})
	return err
}

// RemoveGroupMember removes member from the Group identified by groupID.
func (c *Client) RemoveGroupMember(ctx context.Context, groupID string, member *iamv1.Principal) error {
	_, err := c.admin.RemoveGroupMember(ctx, &iamv1.RemoveGroupMemberRequest{GroupId: groupID, Member: member})
	return err
}

// ListGroupMembers lazily iterates every Principal that is a member of the
// Group identified by groupID.
func (c *Client) ListGroupMembers(ctx context.Context, groupID string) iter.Seq2[*iamv1.Principal, error] {
	return paging.All(func(pageToken string) ([]*iamv1.Principal, string, error) {
		resp, err := c.admin.ListGroupMembers(ctx, &iamv1.ListGroupMembersRequest{GroupId: groupID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Members, resp.NextPageToken, nil
	})
}
