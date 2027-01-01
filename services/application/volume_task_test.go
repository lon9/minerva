package application_test

import (
	"context"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/connecttest"
	"github.com/lon9/minerva/pkg/kubeclient"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/svcoperator"
	"github.com/lon9/minerva/pkg/taskowner"
	"github.com/lon9/minerva/services/application"
)

const testTaskID = "task-1"

// fakeTaskChecker answers CheckOpen from a script: calls beyond the script succeed.
type fakeTaskChecker struct {
	results []error
	calls   int
}

func (f *fakeTaskChecker) CheckOpen(context.Context, string, string) error {
	f.calls++
	if f.calls <= len(f.results) {
		return f.results[f.calls-1]
	}
	return nil
}

func taskVolumeInput(name string) application.VolumeCreateInput {
	in := volumeInput(name, 1)
	in.TaskID = testTaskID
	return in
}

func taskOwnedVolume(id, name, taskID string, protected bool) *paasv1beta1.Volume {
	v := existingVolume(id, name, 1, protected)
	v.Labels[paasv1beta1.LabelVolumeTaskID] = taskID
	return v
}

func TestVolumeService_CreateVolume_LabelsAVolumeOfAnOpenTask(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	checker := &fakeTaskChecker{}
	svc := application.NewVolumeService(c, newDirectory(), application.WithVolumeTaskChecker(checker))

	// Act
	view, err := svc.CreateVolume(context.Background(), taskVolumeInput("data"))

	// Assert
	require.NoError(t, err)
	require.Equal(t, testTaskID, view.Volume.Labels[paasv1beta1.LabelVolumeTaskID])
	require.Equal(t, 2, checker.calls, "the Task is checked before and after the create")
}

func TestVolumeService_CreateVolume_RefusesATaskIDWithoutAChecker(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))

	// Act
	_, err := newVolumeService(c).CreateVolume(context.Background(), taskVolumeInput("data"))

	// Assert
	require.ErrorIs(t, err, taskowner.ErrUnavailable)
	var list paasv1beta1.VolumeList
	require.NoError(t, c.List(context.Background(), &list))
	require.Empty(t, list.Items)
}

func TestVolumeService_CreateVolume_RefusesAClosedTask(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	svc := application.NewVolumeService(c, newDirectory(), application.WithVolumeTaskChecker(&fakeTaskChecker{results: []error{taskowner.ErrNotOpen}}))

	// Act
	_, err := svc.CreateVolume(context.Background(), taskVolumeInput("data"))

	// Assert
	require.ErrorIs(t, err, taskowner.ErrNotOpen)
	var list paasv1beta1.VolumeList
	require.NoError(t, c.List(context.Background(), &list))
	require.Empty(t, list.Items)
}

func TestVolumeService_CreateVolume_UndoesAProtectedVolumeWhenTheTaskClosesMeanwhile(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	quota := &fakeVolumeQuota{}
	checker := &fakeTaskChecker{results: []error{nil, taskowner.ErrNotOpen}}
	svc := application.NewVolumeService(c, newDirectory(), application.WithVolumeTaskChecker(checker), application.WithVolumeQuota(quota))

	// Act
	_, err := svc.CreateVolume(context.Background(), taskVolumeInput("data"))

	// Assert
	require.ErrorIs(t, err, taskowner.ErrNotOpen)
	var list paasv1beta1.VolumeList
	require.NoError(t, c.List(context.Background(), &list))
	require.Empty(t, list.Items, "a Volume of a closed Task must not outlive its cleanup, protected or not")
	require.Equal(t, []quotaCall{{testProject, 1}, {testProject, -1}}, quota.calls)
}

func TestVolumeService_PurgeTask_DeletesOnlyTheTasksVolumes(t *testing.T) {
	// Arrange
	mine := taskOwnedVolume("vol-aaaaaaaaaa", "mine", testTaskID, false)
	other := taskOwnedVolume("vol-bbbbbbbbbb", "other", "task-2", false)
	plain := existingVolume("vol-cccccccccc", "plain", 1, false)
	c := newClient(t, mine, other, plain)
	quota := &fakeVolumeQuota{}
	svc := application.NewVolumeService(c, newDirectory(), application.WithVolumeQuota(quota))

	// Act
	remaining, err := svc.PurgeTask(context.Background(), testProject, testTaskID)

	// Assert
	require.NoError(t, err)
	require.Zero(t, remaining)
	require.True(t, volumeGone(c, "vol-aaaaaaaaaa"))
	require.False(t, volumeGone(c, "vol-bbbbbbbbbb"), "another Task's Volume stays")
	require.False(t, volumeGone(c, "vol-cccccccccc"), "a Volume no Task owns stays")
	require.Equal(t, []quotaCall{{testProject, -1}}, quota.calls)
}

func TestVolumeService_PurgeTask_RefusesAProtectedVolumeAndDeletesTheOthers(t *testing.T) {
	// Arrange
	protected := taskOwnedVolume("vol-aaaaaaaaaa", "keep", testTaskID, true)
	free := taskOwnedVolume("vol-bbbbbbbbbb", "free", testTaskID, false)
	c := newClient(t, protected, free)
	svc := newVolumeService(c)

	// Act
	_, err := svc.PurgeTask(context.Background(), testProject, testTaskID)

	// Assert
	var refusal *svcoperator.TaskRefusal
	require.ErrorAs(t, err, &refusal)
	require.Contains(t, refusal.Reason, "keep")
	require.False(t, volumeGone(c, "vol-aaaaaaaaaa"))
	require.True(t, volumeGone(c, "vol-bbbbbbbbbb"), "one refusal must not keep the others alive")
}

func TestVolumeService_PurgeTask_RefusesAMountedVolumeNamingItsUsers(t *testing.T) {
	// Arrange
	vol := taskOwnedVolume(testVolumeID, "data", testTaskID, false)
	app := &paasv1beta1.Application{}
	app.Name, app.Namespace = "app-1", testNS
	app.Spec.Volumes = []paasv1beta1.VolumeMount{{VolumeRef: testVolumeID, MountPath: "/data"}}
	c := newClient(t, vol, app)

	// Act
	_, err := newVolumeService(c).PurgeTask(context.Background(), testProject, testTaskID)

	// Assert
	var refusal *svcoperator.TaskRefusal
	require.ErrorAs(t, err, &refusal)
	require.Contains(t, refusal.Reason, "app-1")
	require.False(t, volumeGone(c, testVolumeID))
}

func TestVolumeService_PurgeTask_RejectsAnEmptyTaskID(t *testing.T) {
	// Arrange
	c := newClient(t, existingVolume("vol-cccccccccc", "plain", 1, false))

	// Act
	_, err := newVolumeService(c).PurgeTask(context.Background(), testProject, "")

	// Assert
	require.Error(t, err)
	require.False(t, volumeGone(c, "vol-cccccccccc"))
}

func volumeGone(c client.Client, id string) bool {
	var v paasv1beta1.Volume
	err := c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: id}, &v)
	return apierrors.IsNotFound(err)
}

// onTaskClosed calls the operator RPC with a real VolumeService over clusters.
func onTaskClosed(t *testing.T, clusters fakeClusters, clusterID string) (*serviceoperatorv1.OnTaskClosedResponse, error) {
	t.Helper()
	purger := application.NewVolumeService(kubeclient.NewRouted(clusters), newDirectory())
	s := application.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, application.WithTaskPurger(purger))
	return s.OnTaskClosed(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnTaskClosedRequest{
		ProjectId: testProject, TaskId: testTaskID, ClusterId: clusterID,
	})))
}

func TestServiceOperatorServer_OnTaskClosed_AsksOnlyTheProjectsCluster(t *testing.T) {
	// Arrange: cluster a, which does not hold the Project, is down
	b := newClient(t, taskOwnedVolume("vol-aaaaaaaaaa", "mine", testTaskID, false))

	// Act
	resp, err := onTaskClosed(t, fakeClusters{"a": stoppedClient(t), "b": b}, "b")

	// Assert
	require.NoError(t, err)
	require.Equal(t, serviceoperatorv1.OnTaskClosedResponse_STATUS_DONE, resp.GetStatus(), resp.GetReason())
	require.True(t, volumeGone(b, "vol-aaaaaaaaaa"))
}

func TestServiceOperatorServer_OnTaskClosed_FailsWhileTheProjectsClusterIsDownOrUnknown(t *testing.T) {
	for name, clusterID := range map[string]string{"down": "a", "unknown": "gone"} {
		t.Run(name, func(t *testing.T) {
			_, err := onTaskClosed(t, fakeClusters{"a": stoppedClient(t), "b": newClient(t)}, clusterID)

			require.Error(t, err)
		})
	}
}

func TestServiceOperatorServer_OnTaskClosed_RequiresTheCluster(t *testing.T) {
	_, err := onTaskClosed(t, fakeClusters{"a": newClient(t)}, "")

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}
