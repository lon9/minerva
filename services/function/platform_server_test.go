package function_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/kubeclient"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/services/function"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

type fakeFunctionGetter struct {
	err error

	gotProjectID, gotEnvironmentID, gotFunctionID string
}

func (f *fakeFunctionGetter) GetFunction(_ context.Context, projectID, environmentID, functionID string) (*paasv1beta1.Function, error) {
	f.gotProjectID, f.gotEnvironmentID, f.gotFunctionID = projectID, environmentID, functionID
	if f.err != nil {
		return nil, f.err
	}
	return &paasv1beta1.Function{}, nil
}

func verifyFunctionRequest(projectID, environmentID, functionID string) *functionv1.VerifyFunctionOwnershipRequest {
	return &functionv1.VerifyFunctionOwnershipRequest{ProjectId: projectID, EnvironmentId: environmentID, FunctionId: functionID}
}

func TestPlatformServer_VerifyFunctionOwnership_SucceedsWhenFunctionBelongsToProject(t *testing.T) {
	// Arrange
	getter := &fakeFunctionGetter{}
	s := function.NewPlatformServer(getter)

	// Act
	_, err := s.VerifyFunctionOwnership(connecttest.WithRequest(t, kubeclient.WithCluster(context.Background(), "default"), trustedRequest(verifyFunctionRequest("proj-1", "env-1", "fn-1"))))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "proj-1", getter.gotProjectID)
	require.Equal(t, "env-1", getter.gotEnvironmentID)
	require.Equal(t, "fn-1", getter.gotFunctionID)
}

func TestPlatformServer_VerifyFunctionOwnership_RejectsCallerThatIsNotATrustedSystemService(t *testing.T) {
	// Arrange: a tenant user must never be able to probe functions through this RPC.
	getter := &fakeFunctionGetter{}
	s := function.NewPlatformServer(getter)
	req := verifyFunctionRequest("proj-1", "env-1", "fn-1")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")

	// Act
	_, err := s.VerifyFunctionOwnership(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	require.Error(t, err)
	require.Empty(t, getter.gotFunctionID, "the lookup must not run for an untrusted caller")
}

func TestPlatformServer_VerifyFunctionOwnership_RejectsRequestWithoutIdentityHeaders(t *testing.T) {
	// Arrange
	s := function.NewPlatformServer(&fakeFunctionGetter{})

	// Act
	_, err := s.VerifyFunctionOwnership(connecttest.WithRequest(t, context.Background(), verifyFunctionRequest("proj-1", "env-1", "fn-1")))

	// Assert
	require.Error(t, err)
}

func TestPlatformServer_VerifyFunctionOwnership_ReportsMissingFunctionOrEnvironmentAsNotFound(t *testing.T) {
	for name, lookupErr := range map[string]error{
		"function missing":    function.ErrFunctionNotFound,
		"environment missing": envensure.ErrEnvironmentNotFound,
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			s := function.NewPlatformServer(&fakeFunctionGetter{err: lookupErr})

			// Act
			_, err := s.VerifyFunctionOwnership(connecttest.WithRequest(t, context.Background(), trustedRequest(verifyFunctionRequest("proj-1", "env-1", "fn-1"))))

			// Assert
			require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
		})
	}
}

func TestPlatformServer_VerifyFunctionOwnership_ReportsInvalidIDsAsInvalidArgument(t *testing.T) {
	// Arrange
	s := function.NewPlatformServer(&fakeFunctionGetter{err: function.ErrInvalidArgument})

	// Act
	_, err := s.VerifyFunctionOwnership(connecttest.WithRequest(t, context.Background(), trustedRequest(verifyFunctionRequest("proj-1", "env-1", "not valid"))))

	// Assert
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestPlatformServer_VerifyFunctionOwnership_HidesUnexpectedFailures(t *testing.T) {
	// Arrange
	s := function.NewPlatformServer(&fakeFunctionGetter{err: context.DeadlineExceeded})

	// Act
	_, err := s.VerifyFunctionOwnership(connecttest.WithRequest(t, kubeclient.WithCluster(context.Background(), "default"), trustedRequest(verifyFunctionRequest("proj-1", "env-1", "fn-1"))))

	// Assert
	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
	require.NotContains(t, err.Error(), "deadline")
}

func TestPlatformServer_VerifyFunctionOwnership_ReturnsTheClusterTheRequestIsRoutedTo(t *testing.T) {
	// Arrange: function-admin's cluster interceptor puts the Project's
	// workload cluster in the context (ADR-0097).
	s := function.NewPlatformServer(&fakeFunctionGetter{})
	ctx := kubeclient.WithCluster(context.Background(), "west")

	// Act
	resp, err := s.VerifyFunctionOwnership(connecttest.WithRequest(t, ctx, trustedRequest(verifyFunctionRequest("proj-1", "env-1", "fn-1"))))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "west", resp.GetClusterId())
}
