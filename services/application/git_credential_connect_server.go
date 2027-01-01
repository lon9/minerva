package application

import (
	"context"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/proto/paas/application/v1/applicationv1connect"
)

// gitCredentialOps is the subset of *GitCredentialService the Connect handler needs.
type gitCredentialOps interface {
	CreateGitCredential(ctx context.Context, in GitCredentialCreateInput) (*paasv1beta1.GitCredential, error)
	GetGitCredential(ctx context.Context, projectID, environmentID, gitCredentialID string) (*paasv1beta1.GitCredential, error)
	ListGitCredentials(ctx context.Context, projectID, environmentID string, pageSize int, pageToken string) ([]paasv1beta1.GitCredential, string, error)
	DeleteGitCredential(ctx context.Context, projectID, environmentID, gitCredentialID string) error
}

var _ applicationv1connect.GitCredentialServiceHandler = (*Server)(nil)

// WithGitCredentials makes the Server also serve GitCredentialService from ops.
// Without it every GitCredentialService RPC answers UNIMPLEMENTED.
func WithGitCredentials(ops gitCredentialOps) ServerOption {
	return func(s *Server) { s.gitCredentials = ops }
}

// authorizeGitCredentials denies without permission first and only then reports
// that credentials are not configured, so an unauthorised caller learns nothing
// about the deployment.
func (s *Server) authorizeGitCredentials(ctx context.Context, projectID, permissionKey string) error {
	if err := s.requirePermission(ctx, projectID, permissionKey); err != nil {
		return err
	}
	if s.gitCredentials == nil {
		return connect.NewError(connect.CodeUnimplemented, "application: git credentials are not enabled on this server")
	}
	return nil
}

func (s *Server) CreateGitCredential(ctx context.Context, req *applicationv1.CreateGitCredentialRequest) (*applicationv1.GitCredential, error) {
	if err := s.authorizeGitCredentials(ctx, req.GetProjectId(), PermissionGitCredentialsCreate); err != nil {
		return nil, err
	}
	secret := req.GetSecret()
	gc, err := s.gitCredentials.CreateGitCredential(ctx, GitCredentialCreateInput{
		ProjectID:     req.GetProjectId(),
		EnvironmentID: req.GetEnvironmentId(),
		DisplayName:   req.GetDisplayName(),
		Type:          gitCredentialTypeFromProto(req.GetType()),
		Host:          req.GetHost(),
		Secret: GitCredentialSecret{
			Username:      secret.GetUsername(),
			Token:         secret.GetToken(),
			SSHPrivateKey: secret.GetSshPrivateKey(),
			KnownHosts:    secret.GetKnownHosts(),
		},
		GitHub: githubRepositoryInputFromProto(req.GetGithubRepository()),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordResourceEvent(ctx, req.GetProjectId(), auditActionGitCredentialCreate, auditResourceGitCredential, gc.Name,
		gitCredentialEventMetadata(req.GetEnvironmentId(), gc.Spec.DisplayName, gc.Spec.Host))
	return gitCredentialToProto(gc), nil
}

func (s *Server) GetGitCredential(ctx context.Context, req *applicationv1.GetGitCredentialRequest) (*applicationv1.GitCredential, error) {
	if err := s.authorizeGitCredentials(ctx, req.GetProjectId(), PermissionGitCredentialsRead); err != nil {
		return nil, err
	}
	gc, err := s.gitCredentials.GetGitCredential(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetGitCredentialId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return gitCredentialToProto(gc), nil
}

func (s *Server) ListGitCredentials(ctx context.Context, req *applicationv1.ListGitCredentialsRequest) (*applicationv1.ListGitCredentialsResponse, error) {
	if err := s.authorizeGitCredentials(ctx, req.GetProjectId(), PermissionGitCredentialsRead); err != nil {
		return nil, err
	}
	items, next, err := s.gitCredentials.ListGitCredentials(ctx, req.GetProjectId(), req.GetEnvironmentId(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*applicationv1.GitCredential, len(items))
	for i := range items {
		out[i] = gitCredentialToProto(&items[i])
	}
	return &applicationv1.ListGitCredentialsResponse{GitCredentials: out, NextPageToken: next}, nil
}

func (s *Server) DeleteGitCredential(ctx context.Context, req *applicationv1.DeleteGitCredentialRequest) (*applicationv1.DeleteGitCredentialResponse, error) {
	if err := s.authorizeGitCredentials(ctx, req.GetProjectId(), PermissionGitCredentialsDelete); err != nil {
		return nil, err
	}
	if err := s.gitCredentials.DeleteGitCredential(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetGitCredentialId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordResourceEvent(ctx, req.GetProjectId(), auditActionGitCredentialDelete, auditResourceGitCredential, req.GetGitCredentialId(),
		gitCredentialEventMetadata(req.GetEnvironmentId(), "", ""))
	return &applicationv1.DeleteGitCredentialResponse{}, nil
}

func githubRepositoryInputFromProto(r *applicationv1.GitHubRepositoryRef) *GitHubRepositoryInput {
	if r == nil {
		return nil
	}
	return &GitHubRepositoryInput{InstallationID: r.GetGithubInstallationId(), RepositoryID: r.GetRepositoryId()}
}

// gitCredentialToProto carries the metadata only; the Secret is never read.
func gitCredentialToProto(gc *paasv1beta1.GitCredential) *applicationv1.GitCredential {
	var github *applicationv1.GitHubRepositoryRef
	if g := gc.Spec.GitHub; g != nil {
		github = &applicationv1.GitHubRepositoryRef{GithubInstallationId: g.InstallationID, RepositoryId: g.RepositoryID, RepositoryFullName: g.RepositoryFullName}
	}
	return &applicationv1.GitCredential{
		GithubRepository: github,
		GitCredentialId:  gc.Name,
		ProjectId:        gc.Labels[paasv1beta1.LabelProjectID],
		EnvironmentId:    gc.Labels[paasv1beta1.LabelEnvironmentID],
		DisplayName:      gc.Spec.DisplayName,
		Type:             gitCredentialTypeToProto(gc.Spec.Type),
		Host:             gc.Spec.Host,
		CreateTime:       timestamppb.New(gc.CreationTimestamp.Time),
	}
}

// gitCredentialTypeFromProto maps an unspecified or unknown type to "", which
// validation then rejects.
func gitCredentialTypeFromProto(t applicationv1.GitCredentialType) paasv1beta1.GitCredentialType {
	switch t {
	case applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_HTTPS_TOKEN:
		return paasv1beta1.GitCredentialHTTPSToken
	case applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_SSH_KEY:
		return paasv1beta1.GitCredentialSSHKey
	case applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_GITHUB_APP:
		return paasv1beta1.GitCredentialGitHubApp
	default:
		return ""
	}
}

func gitCredentialTypeToProto(t paasv1beta1.GitCredentialType) applicationv1.GitCredentialType {
	switch t {
	case paasv1beta1.GitCredentialHTTPSToken:
		return applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_HTTPS_TOKEN
	case paasv1beta1.GitCredentialSSHKey:
		return applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_SSH_KEY
	case paasv1beta1.GitCredentialGitHubApp:
		return applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_GITHUB_APP
	default:
		return applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_UNSPECIFIED
	}
}
