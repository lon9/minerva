package svcoperator

import (
	"context"
	"fmt"

	"github.com/lon9/minerva/pkg/connecterr"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/caller"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// EnvironmentReaderRole is the predefined role (project.environments.read only)
// the admin services need on a Project to resolve an Environment through Project
// Service, which is how they find an Environment's workload cluster (ADR-0059
// Decision 2, ADR-0097).
const EnvironmentReaderRole = "project.environments.reader"

// ProjectReaderRole is the predefined role (project.projects.read only) a service
// needs on a Project to read it through Project Service, which is how Routing
// Service finds the Project's workload cluster (ADR-0097).
const ProjectReaderRole = "project.projects.reader"

// ServiceGroupRoleGranter is the subset of iamv1.IamPlatformAdminServiceClient a
// service needs to grant its own service group a predefined role on a Project
// (ADR-0098). The grantee is resolved by IAM from the caller's token.
type ServiceGroupRoleGranter interface {
	GrantRoleToServiceGroup(ctx context.Context, in *iamv1.GrantRoleToServiceGroupRequest, opts ...grpc.CallOption) (*iamv1.RoleBinding, error)
}

// ProjectAgentRoleGranter is the subset of iamv1.IamPlatformAdminServiceClient a
// service needs to grant a Project's own Project agent a predefined role on that
// Project (ADR-0132). The grantee is derived by IAM from project_id.
type ProjectAgentRoleGranter interface {
	GrantRoleToProjectAgent(ctx context.Context, in *iamv1.GrantRoleToProjectAgentRequest, opts ...grpc.CallOption) (*iamv1.RoleBinding, error)
}

// GrantRolesToServiceGroup is the body of OnProjectServiceEnabled for a service
// that grants its service group roles on projectID. Every role must be among the
// service's declared grantable_roles. Idempotent: AlreadyExists counts as success.
// A nil granter fails every call explicitly rather than the listener not existing,
// so a misconfigured instance stays diagnosable instead of making Project Service
// see a connection error. service names the caller in error messages.
func GrantRolesToServiceGroup(ctx context.Context, granter ServiceGroupRoleGranter, service, projectID string, roleNames ...string) error {
	if granter == nil {
		return grantRoles(ctx, nil, service, projectID, roleNames)
	}
	return grantRoles(ctx, func(roleName string) error {
		_, err := granter.GrantRoleToServiceGroup(ctx, &iamv1.GrantRoleToServiceGroupRequest{ProjectId: projectID, RoleName: roleName})
		return err
	}, service, projectID, roleNames)
}

// GrantRolesToProjectAgent is GrantRolesToServiceGroup for the Project's own
// Project agent (ADR-0132): each role must be among the service's declared
// grantable_roles, AlreadyExists counts as success, and a nil granter fails
// explicitly.
func GrantRolesToProjectAgent(ctx context.Context, granter ProjectAgentRoleGranter, service, projectID string, roleNames ...string) error {
	if granter == nil {
		return grantRoles(ctx, nil, service, projectID, roleNames)
	}
	return grantRoles(ctx, func(roleName string) error {
		_, err := granter.GrantRoleToProjectAgent(ctx, &iamv1.GrantRoleToProjectAgentRequest{ProjectId: projectID, RoleName: roleName})
		return err
	}, service, projectID, roleNames)
}

// grantRoles runs grant for each role in order. A nil grant means the caller had
// no IAM client configured.
func grantRoles(_ context.Context, grant func(roleName string) error, service, projectID string, roleNames []string) error {
	if projectID == "" {
		return connect.Errorf(connect.CodeInvalidArgument, "%s: on project service enabled: project_id must not be empty", service)
	}
	if grant == nil {
		return connect.NewError(connect.CodeInternal, service+": IAM platform admin address is not configured, cannot self-grant a RoleBinding")
	}
	for _, roleName := range roleNames {
		if err := grant(roleName); err != nil && status.Code(err) != codes.AlreadyExists {
			return connecterr.Cause(connect.CodeInternal, fmt.Errorf("%s: grant role %s for project %s: %w", service, roleName, projectID, err))
		}
	}
	return nil
}

// OnProjectServiceEnabled is the body of OnProjectServiceEnabled for a service
// that only self-grants its service group roles on the project. Only a trusted
// system service (Project Service) may call it.
func OnProjectServiceEnabled(ctx context.Context, header caller.Headers, granter ServiceGroupRoleGranter, service, projectID string, roleNames ...string) error {
	c, err := caller.FromHeaders(header)
	if err != nil {
		return err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return err
	}
	return GrantRolesToServiceGroup(ctx, granter, service, projectID, roleNames...)
}
