package application

import (
	"context"
	"errors"
	"log/slog"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/githubapp"
	"github.com/lon9/minerva/pkg/kubeclient"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/proto/paas/application/v1/applicationv1connect"
)

// applicationGetter is the subset of *Service PlatformServer needs.
type applicationGetter interface {
	GetApplication(ctx context.Context, projectID, environmentID, applicationID string) (*paasv1beta1.Application, error)
}

// PlatformServer implements ApplicationPlatformService: internal-only RPCs
// for other platform services, served on application-admin's internal
// listener and guarded by the trusted_system_service claim alone. It answers
// only "does this Application belong to this Project", never returns the
// Application, so a trusted caller learns no more than it already had to know.
type PlatformServer struct {
	applications applicationGetter
	// jobs serves VerifyJobOwnership; nil answers FAILED_PRECONDITION.
	jobs jobGetter
	// credentials and tokens serve MintGitHubInstallationToken; nil answers FAILED_PRECONDITION.
	credentials gitCredentialGetter
	tokens      githubTokenMinter
	// environments serves GetEnvironmentStatus; nil answers FAILED_PRECONDITION.
	environments environmentReader
	// suspender serves SetEnvironmentSuspended; nil answers FAILED_PRECONDITION.
	suspender environmentSuspender
	// imageUsage serves FindWorkloadsUsingImage; nil answers FAILED_PRECONDITION.
	imageUsage imageUsageFinder
	// audit records MintGitHubInstallationToken's outcomes (IMP-70); nil records nothing.
	audit  auditlog.Recorder
	logger *slog.Logger
}

// imageUsageFinder is what FindWorkloadsUsingImage needs; *ImageUsageFinder implements it.
type imageUsageFinder interface {
	Find(ctx context.Context, projectID, repository, digest string) (ImageUsage, error)
}

// gitCredentialGetter reads a credential's metadata, confirming it belongs to the Project.
type gitCredentialGetter interface {
	GetGitCredential(ctx context.Context, projectID, environmentID, gitCredentialID string) (*paasv1beta1.GitCredential, error)
}

// githubTokenMinter issues a one-repository token for a github-app credential.
type githubTokenMinter interface {
	MintToken(ctx context.Context, projectID string, gc *paasv1beta1.GitCredential) (githubapp.Token, error)
}

// environmentReader reads an Environment CRD for a status report; nil result
// means the Environment exists without a CRD.
type environmentReader interface {
	Existing(ctx context.Context, projectID, environmentID string) (*paasv1beta1.Environment, error)
}

// environmentSuspender sets Environment.spec.suspended (DES-20).
type environmentSuspender interface {
	SetSuspended(ctx context.Context, projectID, environmentID string, suspended bool) error
}

// PlatformOption configures optional PlatformServer collaborators.
type PlatformOption func(*PlatformServer)

// WithJobOwnership enables VerifyJobOwnership.
func WithJobOwnership(jobs jobGetter) PlatformOption {
	return func(s *PlatformServer) { s.jobs = jobs }
}

// WithEnvironmentSuspend enables SetEnvironmentSuspended.
func WithEnvironmentSuspend(suspender environmentSuspender) PlatformOption {
	return func(s *PlatformServer) { s.suspender = suspender }
}

// WithImageUsage enables FindWorkloadsUsingImage.
func WithImageUsage(finder imageUsageFinder) PlatformOption {
	return func(s *PlatformServer) { s.imageUsage = finder }
}

// WithGitHubTokens enables MintGitHubInstallationToken.
func WithGitHubTokens(credentials gitCredentialGetter, tokens githubTokenMinter) PlatformOption {
	return func(s *PlatformServer) { s.credentials, s.tokens = credentials, tokens }
}

// WithPlatformAuditRecorder makes the server record every GitHub token issuance
// (DES-10, ADR-0048 Decision 11): success, and also refusals and failures.
// Recording never changes an RPC's result. A nil recorder is a no-op.
func WithPlatformAuditRecorder(r auditlog.Recorder) PlatformOption {
	return func(s *PlatformServer) { s.audit = r }
}

// WithEnvironmentStatus enables GetEnvironmentStatus.
func WithEnvironmentStatus(environments environmentReader) PlatformOption {
	return func(s *PlatformServer) { s.environments = environments }
}

var _ applicationv1connect.ApplicationPlatformServiceHandler = (*PlatformServer)(nil)

func NewPlatformServer(applications applicationGetter, opts ...PlatformOption) *PlatformServer {
	s := &PlatformServer{applications: applications, logger: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// VerifyApplicationOwnership succeeds only when applicationID exists in
// environmentID and that environment belongs to projectID, and reports the
// cluster that Project lives on. IAM uses it before
// binding a workload identity subject to a ServiceAccount, so one Project's
// admin cannot bind another Project's Application (ADR-0063). It is read-only
// and does not use the caller's identity, so an Operator may call it too (ADR-0127).
func (s *PlatformServer) VerifyApplicationOwnership(ctx context.Context, req *applicationv1.VerifyApplicationOwnershipRequest) (*applicationv1.VerifyApplicationOwnershipResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireOperatorOrTrustedSystemService(); err != nil {
		return nil, err
	}
	_, err = s.applications.GetApplication(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetApplicationId())
	switch {
	case err == nil:
		// The request's cluster routing already resolved the Project's cluster
		// to reach the Application, so this does not call Project Service again.
		clusterID, cerr := kubeclient.ClusterFromContext(ctx)
		if cerr != nil {
			s.logger.ErrorContext(ctx, "application: resolve cluster for ownership check failed", "error", cerr)
			return nil, connect.NewError(connect.CodeInternal, "application: internal error")
		}
		return &applicationv1.VerifyApplicationOwnershipResponse{ClusterId: clusterID}, nil
	case errors.Is(err, ErrApplicationNotFound), errors.Is(err, envensure.ErrEnvironmentNotFound):
		return nil, connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvalidArgument):
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	default:
		s.logger.ErrorContext(ctx, "application: verify ownership failed", "error", err)
		return nil, connect.NewError(connect.CodeInternal, "application: internal error")
	}
}

// GetEnvironmentStatus reports the common status of one Environment from its
// CRD (DES-17, IMP-44). Project Service calls it to fill GetEnvironment and
// ListEnvironments; it returns nothing but the status, so a trusted caller
// learns no more than the Orchestrator already recorded.
func (s *PlatformServer) GetEnvironmentStatus(ctx context.Context, req *applicationv1.GetEnvironmentStatusRequest) (*applicationv1.GetEnvironmentStatusResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if s.environments == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "application: environment status is not configured")
	}
	if req.GetClusterId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "cluster_id is required")
	}
	// The caller (Project Service) names the cluster and vouches that the Environment exists, so
	// neither needs the per-Project lookup that only works once Application is enabled.
	ctx = kubeclient.WithCluster(ctx, req.GetClusterId())
	env, err := s.environments.Existing(ctx, req.GetProjectId(), req.GetEnvironmentId())
	switch {
	case err == nil:
		return &applicationv1.GetEnvironmentStatusResponse{Status: EnvironmentStatus(env)}, nil
	case errors.Is(err, envensure.ErrCRDMissing):
		return &applicationv1.GetEnvironmentStatusResponse{Status: EnvironmentStatus(nil)}, nil
	case errors.Is(err, envensure.ErrProjectMismatch):
		return nil, connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	default:
		s.logger.ErrorContext(ctx, "application: get environment status failed", "error", err)
		return nil, connect.NewError(connect.CodeInternal, "application: internal error")
	}
}

// SetEnvironmentSuspended stops or resumes every workload of one Environment through its CRD
// (DES-20). Project Service calls it when a Project's deletion is requested and when it is
// undeleted. Like GetEnvironmentStatus it takes the cluster from the caller, which also vouches
// that the Environment exists.
func (s *PlatformServer) SetEnvironmentSuspended(ctx context.Context, req *applicationv1.SetEnvironmentSuspendedRequest) (*applicationv1.SetEnvironmentSuspendedResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if s.suspender == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "application: environment suspend is not configured")
	}
	if req.GetClusterId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "cluster_id is required")
	}
	ctx = kubeclient.WithCluster(ctx, req.GetClusterId())
	err = s.suspender.SetSuspended(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetSuspended())
	switch {
	case err == nil:
		return &applicationv1.SetEnvironmentSuspendedResponse{}, nil
	case errors.Is(err, envensure.ErrProjectMismatch):
		return nil, connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	default:
		s.logger.ErrorContext(ctx, "application: set environment suspended failed", "error", err)
		return nil, connect.NewError(connect.CodeInternal, "application: internal error")
	}
}

// FindWorkloadsUsingImage names the live workloads (Release, FunctionVersion, Job) that use an image, for Registry to refuse deleting
// it. It searches every workload cluster itself, so the caller needs no cluster id, and fails when a
// cluster cannot be searched: "unused" must never be an answer built from a partial look.
func (s *PlatformServer) FindWorkloadsUsingImage(ctx context.Context, req *applicationv1.FindWorkloadsUsingImageRequest) (*applicationv1.FindWorkloadsUsingImageResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if s.imageUsage == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "application: image usage lookup is not configured")
	}
	if req.GetProjectId() == "" || req.GetRepository() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "project_id and repository are required")
	}
	usage, err := s.imageUsage.Find(ctx, req.GetProjectId(), req.GetRepository(), req.GetDigest())
	if err != nil {
		s.logger.ErrorContext(ctx, "application: find releases using image failed", "error", err)
		return nil, connect.NewError(connect.CodeUnavailable, "application: could not search every cluster")
	}
	resp := &applicationv1.FindWorkloadsUsingImageResponse{Total: int32(usage.Total)} //nolint:gosec // bounded by the Project's Releases
	for _, u := range usage.Users {
		resp.Users = append(resp.Users, &applicationv1.ImageUser{
			EnvironmentId: u.EnvironmentID, Kind: u.Kind, WorkloadId: u.WorkloadID, VersionId: u.VersionID, Phase: u.Phase,
		})
	}
	return resp, nil
}

// MintGitHubInstallationToken issues the token build-controller clones a github-app
// credential's repository with (ADR-0121 Decision 4). The caller names the Project
// and Environment the Build runs in; the credential must be there, and its
// installation linked to that Project and Active.
func (s *PlatformServer) MintGitHubInstallationToken(ctx context.Context, req *applicationv1.MintGitHubInstallationTokenRequest) (*applicationv1.MintGitHubInstallationTokenResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	msg := req
	if err := c.RequireTrustedSystemService(); err != nil {
		s.recordMint(ctx, c, msg, nil, auditlog.OutcomeDenied, reasonCallerNotAllowed)
		return nil, err
	}
	if s.tokens == nil || s.credentials == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, ErrGitHubNotConfigured.Error()).WithCause(ErrGitHubNotConfigured)
	}
	// A workload cluster's account may only mint for Projects on its own
	// cluster (DES-02, CF-06): the request's cluster routing already resolved
	// the Project's cluster, the caller's registered name says where it runs.
	clusterID, err := kubeclient.ClusterFromContext(ctx)
	if err != nil {
		s.logger.ErrorContext(ctx, "application: resolve cluster for token mint failed", "error", err)
		s.recordMint(ctx, c, msg, nil, auditlog.OutcomeError, reasonClusterUnresolved)
		return nil, connect.NewError(connect.CodeInternal, "application: internal error")
	}
	if err := c.RequireClusterOf(buildServiceName, clusterID); err != nil {
		s.recordMint(ctx, c, msg, nil, auditlog.OutcomeDenied, reasonCallerNotAllowed)
		return nil, err
	}
	gc, err := s.credentials.GetGitCredential(ctx, msg.GetProjectId(), msg.GetEnvironmentId(), msg.GetGitCredentialId())
	if err != nil {
		s.recordMint(ctx, c, msg, nil, mintFailureOutcome(err), mintFailureReason(err))
		return nil, s.mintError(ctx, err)
	}
	tok, err := s.tokens.MintToken(ctx, msg.GetProjectId(), gc)
	if err != nil {
		s.recordMint(ctx, c, msg, gc, mintFailureOutcome(err), mintFailureReason(err))
		return nil, s.mintError(ctx, err)
	}
	s.recordMint(ctx, c, msg, gc, auditlog.OutcomeSuccess, "")
	return &applicationv1.MintGitHubInstallationTokenResponse{Token: tok.Value, ExpireTime: timestamppb.New(tok.ExpiresAt)}, nil
}

// mintError maps service errors to the codes build-controller decides on: the
// FAILED_PRECONDITION and NOT_FOUND answers fail the Build, UNAVAILABLE retries.
func (s *PlatformServer) mintError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, ErrGitCredentialNotFound), errors.Is(err, ErrGitHubInstallationNotFound), errors.Is(err, envensure.ErrEnvironmentNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrGitHubInstallationUnavailable), errors.Is(err, ErrGitHubNotConfigured):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrGitHubTemporarilyUnavailable):
		return connect.NewError(connect.CodeUnavailable, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvalidArgument):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	default:
		s.logger.ErrorContext(ctx, "application: mint github installation token failed", "error", err)
		return connect.NewError(connect.CodeInternal, "application: internal error")
	}
}

// buildServiceName is the trusted service whose workload-cluster accounts
// call MintGitHubInstallationToken (build-controller).
const buildServiceName = "build"
