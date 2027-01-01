package workspace_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/taskowner"
	"github.com/lon9/minerva/services/workspace"
)

const (
	testVolumeID = "vol-aaaaaaaaaa"
	testTaskID   = "6f1c1c1e-5b0e-4a53-9f43-1f0f7d7e2a10"
)

func rwxVolume(id string, mutate func(*paasv1beta1.Volume)) *paasv1beta1.Volume {
	v := &paasv1beta1.Volume{
		ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: testNS, Labels: map[string]string{
			paasv1beta1.LabelProjectID: testProject, paasv1beta1.LabelEnvironmentID: testEnvID,
		}},
		Spec: paasv1beta1.VolumeSpec{Name: "shared", DisplayName: "shared", SizeGB: 1, AccessMode: paasv1beta1.VolumeAccessModeReadWriteMany},
	}
	if mutate != nil {
		mutate(v)
	}
	return v
}

func volumeInput(taskID string, mounts ...workspace.VolumeMountInput) workspace.CreateInput {
	in := createInput()
	in.TaskID, in.Volumes = taskID, mounts
	return in
}

func work(path string) workspace.VolumeMountInput {
	return workspace.VolumeMountInput{VolumeID: testVolumeID, MountPath: path}
}

func TestCreateWorkspaceShowsTheTasksDirectoryAndTheSharedOneReadOnly(t *testing.T) {
	// Arrange
	f := newFixture(t, []client.Object{rwxVolume(testVolumeID, nil)}, openTasks())
	in := volumeInput(testTaskID, workspace.VolumeMountInput{VolumeID: testVolumeID, MountPath: "/repo", SharedMountPath: "/objects"})

	// Act
	ws, err := f.svc.CreateWorkspace(context.Background(), in)

	// Assert
	require.NoError(t, err)
	assert.Equal(t, []paasv1beta1.WorkspaceVolumeMount{
		{VolumeRef: testVolumeID, MountPath: "/repo", SubPath: "tasks/" + testTaskID},
		{VolumeRef: testVolumeID, MountPath: "/objects", SubPath: "shared", ReadOnly: true},
	}, ws.Spec.Volumes)
}

func TestCreateWorkspaceWithoutATaskUsesItsOwnDirectory(t *testing.T) {
	// Arrange
	f := newFixture(t, []client.Object{rwxVolume(testVolumeID, nil)}, openTasks())

	// Act
	ws, err := f.svc.CreateWorkspace(context.Background(), volumeInput("", work("/repo")))

	// Assert
	require.NoError(t, err)
	require.Len(t, ws.Spec.Volumes, 1)
	assert.Equal(t, "workspaces/"+wsID(1), ws.Spec.Volumes[0].SubPath)
}

func TestCreateWorkspaceRefusesAVolumeItCannotShare(t *testing.T) {
	cases := map[string]*paasv1beta1.Volume{
		"read-write-once": rwxVolume(testVolumeID, func(v *paasv1beta1.Volume) { v.Spec.AccessMode = paasv1beta1.VolumeAccessModeReadWriteOnce }),
		"unset mode":      rwxVolume(testVolumeID, func(v *paasv1beta1.Volume) { v.Spec.AccessMode = "" }),
		"another project": rwxVolume(testVolumeID, func(v *paasv1beta1.Volume) { v.Labels[paasv1beta1.LabelProjectID] = "other" }),
		"being deleted": rwxVolume(testVolumeID, func(v *paasv1beta1.Volume) {
			now := metav1.Now()
			v.DeletionTimestamp, v.Finalizers = &now, []string{paasv1beta1.VolumeFinalizer}
		}),
	}
	for name, vol := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newFixture(t, []client.Object{vol}, openTasks())

			// Act
			_, err := f.svc.CreateWorkspace(context.Background(), volumeInput(testTaskID, work("/repo")))

			// Assert
			require.ErrorIs(t, err, workspace.ErrVolumeUnusable)
			var list paasv1beta1.WorkspaceList
			require.NoError(t, f.kube.List(context.Background(), &list))
			assert.Empty(t, list.Items, "nothing is created, and the name is not kept")
		})
	}
}

func TestCreateWorkspaceRefusesAMissingVolume(t *testing.T) {
	// Arrange
	f := newFixture(t, nil, openTasks())

	// Act
	_, err := f.svc.CreateWorkspace(context.Background(), volumeInput(testTaskID, work("/repo")))

	// Assert
	require.ErrorIs(t, err, workspace.ErrVolumeUnusable)
}

func TestCreateWorkspaceRejectsMalformedVolumeRequests(t *testing.T) {
	twoVolumes := []workspace.VolumeMountInput{
		{VolumeID: "vol-aaaaaaaaaa", MountPath: "/a"}, {VolumeID: "vol-bbbbbbbbbb", MountPath: "/b"}, {VolumeID: "vol-cccccccccc", MountPath: "/c"},
	}
	cases := map[string]workspace.CreateInput{
		"task_id with no volumes": volumeInput(testTaskID),
		"task_id that is no uuid": volumeInput("../other", work("/repo")),
		"task_id with a slash":    volumeInput("6f1c1c1e-5b0e-4a53-9f43-1f0f7d7e2a10/x", work("/repo")),
		"malformed volume id":     volumeInput(testTaskID, workspace.VolumeMountInput{VolumeID: "../vol", MountPath: "/repo"}),
		"relative path":           volumeInput(testTaskID, work("repo")),
		"path with ..":            volumeInput(testTaskID, work("/repo/../etc")),
		"path under /etc":         volumeInput(testTaskID, work("/etc/repo")),
		"path is the root":        volumeInput(testTaskID, work("/")),
		"path is the workspace":   volumeInput(testTaskID, work("/workspace")),
		"shared path equals work": volumeInput(testTaskID, workspace.VolumeMountInput{VolumeID: testVolumeID, MountPath: "/repo", SharedMountPath: "/repo"}),
		"same volume twice":       volumeInput(testTaskID, work("/a"), work("/b")),
		"too many volumes":        volumeInput(testTaskID, twoVolumes...),
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newFixture(t, []client.Object{rwxVolume(testVolumeID, nil)}, openTasks())

			// Act
			_, err := f.svc.CreateWorkspace(context.Background(), in)

			// Assert
			require.ErrorIs(t, err, workspace.ErrInvalidArgument)
		})
	}
}

// taskChecker answers each CheckOpen with the next of its errors, then nil.
type taskChecker struct{ answers []error }

func (c *taskChecker) CheckOpen(context.Context, string, string) error {
	if len(c.answers) == 0 {
		return nil
	}
	answer := c.answers[0]
	c.answers = c.answers[1:]
	return answer
}

func openTasks() workspace.Option { return workspace.WithTaskChecker(&taskChecker{}) }

// The task_id names a directory of a shared Volume, so it has to be an open Task of this Project:
// a closed one's directory is being cleaned up, and mounting it would hold that back.
func TestCreateWorkspaceRefusesATaskThatIsNotOpen(t *testing.T) {
	cases := map[string]struct {
		checker taskowner.Checker
		want    error
	}{
		"not open":                {&taskChecker{answers: []error{taskowner.ErrNotOpen}}, taskowner.ErrNotOpen},
		"closed while creating":   {&taskChecker{answers: []error{nil, taskowner.ErrNotOpen}}, taskowner.ErrNotOpen},
		"tasks cannot be checked": {nil, taskowner.ErrUnavailable},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newFixture(t, []client.Object{rwxVolume(testVolumeID, nil)}, workspace.WithTaskChecker(tc.checker))

			// Act
			_, err := f.svc.CreateWorkspace(context.Background(), volumeInput(testTaskID, work("/repo")))

			// Assert
			require.ErrorIs(t, err, tc.want)
			var list paasv1beta1.WorkspaceList
			require.NoError(t, f.kube.List(context.Background(), &list))
			assert.Empty(t, list.Items)
		})
	}
}
