package build_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/services/build"
)

func countBuilds(t *testing.T, c client.Client) int {
	t.Helper()
	var list paasv1beta1.BuildList
	require.NoError(t, c.List(context.Background(), &list))
	return len(list.Items)
}

func requestInput(requestID string) build.TriggerInput {
	in := triggerInput()
	in.RequestID = requestID
	return in
}

func TestService_TriggerBuild_SameRequestIDReturnsTheBuildOfTheFirstCall(t *testing.T) {
	c := newClient(t, environment(testProject, true))
	svc := build.NewService(c)

	first, err1 := svc.TriggerBuild(context.Background(), requestInput("req-1"))
	second, err2 := svc.TriggerBuild(context.Background(), requestInput("req-1"))

	require.NoError(t, err1)
	require.NoError(t, err2)
	require.True(t, workloadid.Valid(workloadid.Build, first.Name), "name %q", first.Name)
	require.Equal(t, first.Name, second.Name)
	require.Equal(t, 1, countBuilds(t, c))
}

func TestService_TriggerBuild_DifferentRequestIDDestinationOrScopeStartsAnotherBuild(t *testing.T) {
	c := newClient(t, environment(testProject, true))
	svc := build.NewService(c)
	otherDestination := requestInput("req-1")
	otherDestination.DestinationRepository = "api"
	otherScope := requestInput("req-1")
	otherScope.RequestScope = "deploy-function"

	for _, in := range []build.TriggerInput{requestInput("req-1"), requestInput("req-2"), otherDestination, otherScope} {
		_, err := svc.TriggerBuild(context.Background(), in)
		require.NoError(t, err)
	}

	require.Equal(t, 4, countBuilds(t, c))
}

func TestService_TriggerBuild_RetrySucceedsWhileTheQueueIsFull(t *testing.T) {
	c := newClient(t, environment(testProject, true))
	svc := build.NewService(c, build.WithMaxQueuedPerEnvironment(1))
	first, err := svc.TriggerBuild(context.Background(), requestInput("req-1"))
	require.NoError(t, err)

	retried, err := svc.TriggerBuild(context.Background(), requestInput("req-1"))

	require.NoError(t, err)
	require.Equal(t, first.Name, retried.Name)
}

func TestService_TriggerBuild_RejectsATooLongRequestID(t *testing.T) {
	c := newClient(t, environment(testProject, true))

	_, err := build.NewService(c).TriggerBuild(context.Background(), requestInput(strings.Repeat("r", 129)))

	require.ErrorIs(t, err, build.ErrInvalidArgument)
	require.Zero(t, countBuilds(t, c))
}
