package application

import (
	"context"
	"strconv"

	"google.golang.org/protobuf/types/known/timestamppb"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/githubapp"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/proto/paas/application/v1/applicationv1connect"
)

// githubAppOps is the subset of *GitHubAppService the Connect handler needs.
type githubAppOps interface {
	InstallURL(ctx context.Context, projectID, principalID string) (string, error)
	CompleteInstallation(ctx context.Context, projectID, principalID string, installationID int64, code, state string) (*paasv1beta1.GitHubInstallation, string, error)
	ListInstallations(ctx context.Context, projectID string) ([]paasv1beta1.GitHubInstallation, error)
	DeleteInstallation(ctx context.Context, projectID string, installationID int64) error
	ListRepositories(ctx context.Context, projectID string, installationID int64) ([]githubapp.Repository, error)
}

var _ applicationv1connect.GitHubAppServiceHandler = (*Server)(nil)

// WithGitHubApp makes the Server also serve GitHubAppService from ops. Without
// it every GitHubAppService RPC answers FAILED_PRECONDITION: the deployment has
// no GitHub App registered.
func WithGitHubApp(ops githubAppOps) ServerOption {
	return func(s *Server) { s.githubApp = ops }
}

// authorizeGitHubApp denies without permission first and only then reports that
// the App is not configured, so an unauthorised caller learns nothing about the
// deployment. It returns the caller's principal id.
func (s *Server) authorizeGitHubApp(ctx context.Context, projectID, permissionKey string) (string, error) {
	if err := s.requirePermission(ctx, projectID, permissionKey); err != nil {
		return "", err
	}
	if s.githubApp == nil {
		return "", s.connectError(ctx, ErrGitHubNotConfigured)
	}
	c, err := caller.FromContext(ctx)
	if err != nil {
		return "", err
	}
	return c.Principal.ID, nil
}

func (s *Server) GetGitHubInstallUrl(ctx context.Context, req *applicationv1.GetGitHubInstallUrlRequest) (*applicationv1.GetGitHubInstallUrlResponse, error) {
	principalID, err := s.authorizeGitHubApp(ctx, req.GetProjectId(), PermissionGitCredentialsCreate)
	if err != nil {
		return nil, err
	}
	u, err := s.githubApp.InstallURL(ctx, req.GetProjectId(), principalID)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &applicationv1.GetGitHubInstallUrlResponse{InstallUrl: u}, nil
}

func (s *Server) CompleteGitHubInstallation(ctx context.Context, req *applicationv1.CompleteGitHubInstallationRequest) (*applicationv1.GitHubInstallation, error) {
	principalID, err := s.authorizeGitHubApp(ctx, req.GetProjectId(), PermissionGitCredentialsCreate)
	if err != nil {
		return nil, err
	}
	gi, movedFrom, err := s.githubApp.CompleteInstallation(ctx, req.GetProjectId(), principalID, req.GetGithubInstallationId(), req.GetCode(), req.GetState())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if movedFrom != "" {
		s.recordResourceEvent(ctx, movedFrom, auditActionGitHubInstallationUnlink, auditResourceGitHubInstallation,
			strconv.FormatInt(gi.Spec.InstallationID, 10), githubInstallationEventMetadata(gi.Spec.AccountLogin))
	}
	s.recordResourceEvent(ctx, req.GetProjectId(), auditActionGitHubInstallationLink, auditResourceGitHubInstallation,
		strconv.FormatInt(gi.Spec.InstallationID, 10), githubInstallationEventMetadata(gi.Spec.AccountLogin))
	return githubInstallationToProto(gi), nil
}

func (s *Server) ListGitHubInstallations(ctx context.Context, req *applicationv1.ListGitHubInstallationsRequest) (*applicationv1.ListGitHubInstallationsResponse, error) {
	if _, err := s.authorizeGitHubApp(ctx, req.GetProjectId(), PermissionGitCredentialsRead); err != nil {
		return nil, err
	}
	items, err := s.githubApp.ListInstallations(ctx, req.GetProjectId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*applicationv1.GitHubInstallation, len(items))
	for i := range items {
		out[i] = githubInstallationToProto(&items[i])
	}
	return &applicationv1.ListGitHubInstallationsResponse{Installations: out}, nil
}

func (s *Server) DeleteGitHubInstallation(ctx context.Context, req *applicationv1.DeleteGitHubInstallationRequest) (*applicationv1.DeleteGitHubInstallationResponse, error) {
	if _, err := s.authorizeGitHubApp(ctx, req.GetProjectId(), PermissionGitCredentialsDelete); err != nil {
		return nil, err
	}
	if err := s.githubApp.DeleteInstallation(ctx, req.GetProjectId(), req.GetGithubInstallationId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordResourceEvent(ctx, req.GetProjectId(), auditActionGitHubInstallationUnlink, auditResourceGitHubInstallation,
		strconv.FormatInt(req.GetGithubInstallationId(), 10), githubInstallationEventMetadata(""))
	return &applicationv1.DeleteGitHubInstallationResponse{}, nil
}

func (s *Server) ListGitHubRepositories(ctx context.Context, req *applicationv1.ListGitHubRepositoriesRequest) (*applicationv1.ListGitHubRepositoriesResponse, error) {
	if _, err := s.authorizeGitHubApp(ctx, req.GetProjectId(), PermissionGitCredentialsRead); err != nil {
		return nil, err
	}
	repos, err := s.githubApp.ListRepositories(ctx, req.GetProjectId(), req.GetGithubInstallationId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*applicationv1.GitHubRepository, len(repos))
	for i, r := range repos {
		out[i] = &applicationv1.GitHubRepository{RepositoryId: r.ID, FullName: r.FullName, Private: r.Private}
	}
	return &applicationv1.ListGitHubRepositoriesResponse{Repositories: out}, nil
}

func githubInstallationToProto(gi *paasv1beta1.GitHubInstallation) *applicationv1.GitHubInstallation {
	return &applicationv1.GitHubInstallation{
		GithubInstallationId: gi.Spec.InstallationID,
		ProjectId:            gi.Spec.ProjectID,
		AccountLogin:         gi.Spec.AccountLogin,
		AccountType:          gi.Spec.AccountType,
		RepositorySelection:  gi.Spec.RepositorySelection,
		State:                githubInstallationStateToProto(gi.Status.State),
		CreateTime:           timestamppb.New(gi.CreationTimestamp.Time),
	}
}

func githubInstallationStateToProto(s paasv1beta1.GitHubInstallationState) applicationv1.GitHubInstallationState {
	switch s {
	case paasv1beta1.GitHubInstallationActive:
		return applicationv1.GitHubInstallationState_GIT_HUB_INSTALLATION_STATE_ACTIVE
	case paasv1beta1.GitHubInstallationSuspended:
		return applicationv1.GitHubInstallationState_GIT_HUB_INSTALLATION_STATE_SUSPENDED
	case paasv1beta1.GitHubInstallationDeleted:
		return applicationv1.GitHubInstallationState_GIT_HUB_INSTALLATION_STATE_DELETED
	default:
		return applicationv1.GitHubInstallationState_GIT_HUB_INSTALLATION_STATE_UNSPECIFIED
	}
}
