package orchestrator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func TestBuildWorkspacePod_PlanSizes(t *testing.T) {
	cases := map[paasv1beta1.WorkspacePlan]struct{ cpu, memory, disk string }{
		paasv1beta1.WorkspacePlanSmall:  {"500m", "512Mi", "2Gi"},
		paasv1beta1.WorkspacePlanMedium: {"1", "1Gi", "4Gi"},
		paasv1beta1.WorkspacePlanLarge:  {"4", "8Gi", "20Gi"},
	}
	for plan, want := range cases {
		t.Run(string(plan), func(t *testing.T) {
			// Arrange
			ws := &paasv1beta1.Workspace{
				ObjectMeta: metav1.ObjectMeta{Name: "ws-a", Namespace: "env-a"},
				Spec:       paasv1beta1.WorkspaceSpec{Plan: plan},
			}

			// Act
			pod := buildWorkspacePod(ws)

			// Assert
			require.Len(t, pod.Spec.Containers, 1)
			res := pod.Spec.Containers[0].Resources
			assert.Equal(t, want.cpu, res.Requests.Cpu().String())
			assert.Equal(t, want.memory, res.Requests.Memory().String())
			assert.Equal(t, want.disk, res.Requests.StorageEphemeral().String())
			assert.Equal(t, res.Requests, res.Limits)
		})
	}
}

func workspaceWithVolumes(mounts ...paasv1beta1.WorkspaceVolumeMount) *paasv1beta1.Workspace {
	return &paasv1beta1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "ws-a", Namespace: "env-a"},
		Spec:       paasv1beta1.WorkspaceSpec{Plan: paasv1beta1.WorkspacePlanSmall, Volumes: mounts},
	}
}

func TestBuildWorkspacePod_MountsEachDirectoryOfAVolumeFromOnePodVolume(t *testing.T) {
	// Arrange
	ws := workspaceWithVolumes(
		paasv1beta1.WorkspaceVolumeMount{VolumeRef: "vol-aaaaaaaaaa", MountPath: "/work", SubPath: "tasks/t1"},
		paasv1beta1.WorkspaceVolumeMount{VolumeRef: "vol-aaaaaaaaaa", MountPath: "/shared", SubPath: "shared", ReadOnly: true},
	)

	// Act
	pod := buildWorkspacePod(ws)

	// Assert
	var claims []string
	for _, v := range pod.Spec.Volumes {
		if v.PersistentVolumeClaim != nil {
			claims = append(claims, v.PersistentVolumeClaim.ClaimName)
		}
	}
	assert.Equal(t, []string{"vol-aaaaaaaaaa"}, claims, "one claim, however many directories of it are shown")
	mounts := pod.Spec.Containers[0].VolumeMounts
	require.Len(t, mounts, 3, "the workspace's own disk and the two directories")
	byPath := map[string]corev1MountView{}
	for _, m := range mounts {
		byPath[m.MountPath] = corev1MountView{name: m.Name, sub: m.SubPath, readOnly: m.ReadOnly}
	}
	assert.Equal(t, corev1MountView{name: "vol-aaaaaaaaaa", sub: "tasks/t1"}, byPath["/work"])
	assert.Equal(t, corev1MountView{name: "vol-aaaaaaaaaa", sub: "shared", readOnly: true}, byPath["/shared"])
	assert.Contains(t, byPath, workspaceDir, "the workspace's own disk stays")
}

func TestBuildWorkspacePod_WithoutVolumesHasOnlyItsOwnDisk(t *testing.T) {
	// Act
	pod := buildWorkspacePod(workspaceWithVolumes())

	// Assert
	assert.Len(t, pod.Spec.Volumes, 1)
	assert.Len(t, pod.Spec.Containers[0].VolumeMounts, 1)
}

type corev1MountView struct {
	name, sub string
	readOnly  bool
}
