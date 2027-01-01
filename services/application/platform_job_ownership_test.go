package application_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/kubeclient"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

type fakeJobGetter struct {
	err error

	gotProjectID, gotEnvironmentID, gotJobID string
}

func (f *fakeJobGetter) GetJob(_ context.Context, projectID, environmentID, jobID string) (*paasv1beta1.Job, error) {
	f.gotProjectID, f.gotEnvironmentID, f.gotJobID = projectID, environmentID, jobID
	if f.err != nil {
		return nil, f.err
	}
	return &paasv1beta1.Job{}, nil
}

func verifyJobRequest(projectID, environmentID, jobID string) *applicationv1.VerifyJobOwnershipRequest {
	return &applicationv1.VerifyJobOwnershipRequest{ProjectId: projectID, EnvironmentId: environmentID, JobId: jobID}
}

func newJobOwnershipServer(jobs *fakeJobGetter) *application.PlatformServer {
	return application.NewPlatformServer(&fakeApplicationGetter{}, application.WithJobOwnership(jobs))
}

func TestPlatformServer_VerifyJobOwnership_SucceedsWhenJobBelongsToProject(t *testing.T) {
	// Arrange
	jobs := &fakeJobGetter{}
	s := newJobOwnershipServer(jobs)

	// Act
	_, err := s.VerifyJobOwnership(connecttest.WithRequest(t, kubeclient.WithCluster(context.Background(), "default"), trustedRequest(verifyJobRequest("proj-1", "env-1", "job-1"))))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "proj-1", jobs.gotProjectID)
	require.Equal(t, "env-1", jobs.gotEnvironmentID)
	require.Equal(t, "job-1", jobs.gotJobID)
}

func TestPlatformServer_VerifyJobOwnership_RejectsCallerThatIsNotATrustedSystemService(t *testing.T) {
	// Arrange: a tenant user must never be able to probe Jobs through this RPC.
	jobs := &fakeJobGetter{}
	s := newJobOwnershipServer(jobs)
	req := verifyJobRequest("proj-1", "env-1", "job-1")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")

	// Act
	_, err := s.VerifyJobOwnership(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	require.Error(t, err)
	require.Empty(t, jobs.gotJobID, "the lookup must not run for an untrusted caller")
}

func TestPlatformServer_VerifyJobOwnership_RejectsRequestWithoutIdentityHeaders(t *testing.T) {
	// Arrange
	s := newJobOwnershipServer(&fakeJobGetter{})

	// Act
	_, err := s.VerifyJobOwnership(connecttest.WithRequest(t, context.Background(), verifyJobRequest("proj-1", "env-1", "job-1")))

	// Assert
	require.Error(t, err)
}

func TestPlatformServer_VerifyJobOwnership_ReportsMissingJobOrEnvironmentAsNotFound(t *testing.T) {
	for name, lookupErr := range map[string]error{
		"job missing":         application.ErrJobNotFound,
		"environment missing": envensure.ErrEnvironmentNotFound,
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			s := newJobOwnershipServer(&fakeJobGetter{err: lookupErr})

			// Act
			_, err := s.VerifyJobOwnership(connecttest.WithRequest(t, context.Background(), trustedRequest(verifyJobRequest("proj-1", "env-1", "job-1"))))

			// Assert
			require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
		})
	}
}

func TestPlatformServer_VerifyJobOwnership_ReportsInvalidIDsAsInvalidArgument(t *testing.T) {
	// Arrange
	s := newJobOwnershipServer(&fakeJobGetter{err: application.ErrInvalidArgument})

	// Act
	_, err := s.VerifyJobOwnership(connecttest.WithRequest(t, context.Background(), trustedRequest(verifyJobRequest("proj-1", "env-1", "not valid"))))

	// Assert
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestPlatformServer_VerifyJobOwnership_ReturnsTheClusterTheRequestIsRoutedTo(t *testing.T) {
	// Arrange: application-admin's cluster interceptor puts the Project's
	// workload cluster in the context (ADR-0097).
	s := newJobOwnershipServer(&fakeJobGetter{})
	ctx := kubeclient.WithCluster(context.Background(), "west")

	// Act
	resp, err := s.VerifyJobOwnership(connecttest.WithRequest(t, ctx, trustedRequest(verifyJobRequest("proj-1", "env-1", "job-1"))))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "west", resp.GetClusterId())
}

func TestPlatformServer_VerifyJobOwnership_FailsPreconditionWhenJobsAreNotConfigured(t *testing.T) {
	// Arrange
	s := application.NewPlatformServer(&fakeApplicationGetter{})

	// Act
	_, err := s.VerifyJobOwnership(connecttest.WithRequest(t, context.Background(), trustedRequest(verifyJobRequest("proj-1", "env-1", "job-1"))))

	// Assert
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}
