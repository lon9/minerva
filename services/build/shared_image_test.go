package build_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/authztest"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/build"
)

const (
	sharedRegistryHost = "registry.example.com"
	sharedOwnerProject = "473ce995-4359-4004-86ee-92ee5faa3442"
	sharedDigest       = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

func triggerImageRequest(image string) *buildv1.TriggerBuildRequest {
	return withCaller(&buildv1.TriggerBuildRequest{
		ProjectId: testProject, EnvironmentId: testEnvID,
		Source: &buildv1.BuildSource{Source: &buildv1.BuildSource_ExistingImage{ExistingImage: image}},
	})
}

func sharedImageServer(ops *fakeBuildOps, authz *authztest.FakePermissionChecker) *build.Server {
	return build.NewServer(ops, authz, build.WithSharedRegistryImages(sharedRegistryHost))
}

func TestServer_TriggerBuild_SharedImageRequiresTheCallersProjectAgentToReadIt(t *testing.T) {
	// Arrange
	ops := &fakeBuildOps{b: sampleBuild()}
	authz := authztest.NewAllowAllPermissionChecker()

	// Act
	_, err := sharedImageServer(ops, authz).TriggerBuild(connecttest.WithRequest(t, context.Background(), triggerImageRequest(sharedRegistryHost+"/"+sharedOwnerProject+"/web@"+sharedDigest)))

	// Assert: the second check is the Build's project agent against the image's owner
	require.NoError(t, err)
	require.Equal(t, 2, authz.Calls)
	require.Equal(t, sharedOwnerProject, authz.GotProjectID)
	require.Equal(t, "registry.repositories.read", authz.GotPermissionKey)
	require.Equal(t, iamv1.PrincipalType_PRINCIPAL_TYPE_PROJECT_AGENT, authz.GotPrincipal.GetPrincipalType())
	require.Equal(t, testProject, authz.GotPrincipal.GetPrincipalId())
	require.Equal(t, 1, ops.calls)
}

func TestServer_TriggerBuild_SharedImageTheAgentCannotReadFailsAtCreation(t *testing.T) {
	// Arrange: holds builds.create, but the owner has not shared the image
	ops := &fakeBuildOps{b: sampleBuild()}
	authz := authztest.NewAllowOnlyPermissionChecker(build.PermissionBuildsCreate)

	// Act
	_, err := sharedImageServer(ops, authz).TriggerBuild(connecttest.WithRequest(t, context.Background(), triggerImageRequest(sharedRegistryHost+"/"+sharedOwnerProject+"/web@"+sharedDigest)))

	// Assert
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	require.Zero(t, ops.calls, "no Build may be created")
}

func TestServer_TriggerBuild_SharedImageIsRejectedBeforeAnyCheckWhenItIsNotPinnedByDigest(t *testing.T) {
	ops := &fakeBuildOps{b: sampleBuild()}
	authz := authztest.NewAllowAllPermissionChecker()

	_, err := sharedImageServer(ops, authz).TriggerBuild(connecttest.WithRequest(t, context.Background(), triggerImageRequest(sharedRegistryHost+"/"+sharedOwnerProject+"/web:v1")))

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.ErrorContains(t, err, "digest")
	require.Equal(t, 1, authz.Calls, "only the builds.create check ran")
	require.Zero(t, ops.calls)
}

func TestServer_TriggerBuild_SharedImageOwnerThatIsNotAProjectIDIsInvalid(t *testing.T) {
	ops := &fakeBuildOps{b: sampleBuild()}
	authz := authztest.NewAllowAllPermissionChecker()

	_, err := sharedImageServer(ops, authz).TriggerBuild(connecttest.WithRequest(t, context.Background(), triggerImageRequest(sharedRegistryHost+"/not-a-project/web@"+sharedDigest)))

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Equal(t, 1, authz.Calls, "IAM must not be asked about a malformed project id")
	require.Zero(t, ops.calls)
}

func TestServer_TriggerBuild_ImagesThatAreNotSharedNeedNoExtraCheck(t *testing.T) {
	for name, image := range map[string]string{
		"own project":       sharedRegistryHost + "/" + testProject + "/web:v1",
		"external registry": "ghcr.io/org/web:v1",
	} {
		t.Run(name, func(t *testing.T) {
			ops := &fakeBuildOps{b: sampleBuild()}
			authz := authztest.NewAllowAllPermissionChecker()

			_, err := sharedImageServer(ops, authz).TriggerBuild(connecttest.WithRequest(t, context.Background(), triggerImageRequest(image)))

			require.NoError(t, err)
			require.Equal(t, 1, authz.Calls, "only the builds.create check ran")
		})
	}
}

func TestServer_TriggerBuild_SharedImageFailsClosedWhenTheAgentCheckCannotRun(t *testing.T) {
	ops := &fakeBuildOps{b: sampleBuild()}
	authz := &authztest.FakePermissionChecker{Allowed: true, ErrForKey: map[string]error{"registry.repositories.read": errors.New("authz down")}}

	_, err := sharedImageServer(ops, authz).TriggerBuild(connecttest.WithRequest(t, context.Background(), triggerImageRequest(sharedRegistryHost+"/"+sharedOwnerProject+"/web@"+sharedDigest)))

	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
	require.NotContains(t, err.Error(), "authz down")
	require.Zero(t, ops.calls)
}
