package devcluster

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/services/application"
)

const (
	volumeWait = 3 * time.Minute
	// volumeFSGroup is the fsGroup the Orchestrator puts on Pods that mount a Volume (65532).
	volumeFSGroup = int64(65532)
)

// volumePod is restrictedPod (gVisor, non-root, every capability dropped) mounting claim at
// /data the way a Deployment of an Application with a Volume does, fsGroup included.
func volumePod(name, claim string) *corev1.Pod {
	pod := restrictedPod(name, "sleep", "3600")
	group := volumeFSGroup
	pod.Spec.SecurityContext.FSGroup = &group
	pod.Spec.Volumes = []corev1.Volume{{
		Name:         "data",
		VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: claim}},
	}}
	pod.Spec.Containers[0].VolumeMounts = []corev1.VolumeMount{{Name: "data", MountPath: "/data"}}
	return pod
}

// ADR-0176 on a real cluster: the Orchestrator in the stack makes the PVC, the claim stays
// Pending until its first Pod (WaitForFirstConsumer), a gVisor non-root Pod can write to it, and
// the data is still there for the next Pod after the first one is gone.
func TestVolume_DataSurvivesAPodBeingRecreated(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	if err := c.ctrl.List(ctx, &paasv1beta1.VolumeList{}, client.Limit(1)); err != nil {
		t.Skipf("Volume CRD (volumes.paas.dev) is not installed; rerun `make dev-stack-up`: %v", err)
	}

	// Arrange
	projectID, environmentID := c.environmentIDs(ctx, t)
	namespace := paasv1beta1.NamespaceName(environmentID)
	dir := staticDirectory{info: envensure.Info{ID: environmentID, ProjectID: projectID, Name: "Production"}}
	volumes := application.NewVolumeService(c.ctrl, dir)
	view, err := volumes.CreateVolume(ctx, application.VolumeCreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, Name: "data", SizeGB: 1,
	})
	require.NoError(t, err)
	id := view.Volume.Name
	status := func() paasv1beta1.VolumePhase {
		got, err := volumes.GetVolume(ctx, projectID, environmentID, id)
		if err != nil {
			return ""
		}
		return got.Volume.Status.Phase
	}

	// Assert: the stack's Orchestrator makes the claim, which waits for its first Pod.
	require.Eventually(t, func() bool { return status() == paasv1beta1.VolumePhasePending }, volumeWait, 2*time.Second,
		"the Volume should be Pending until a Pod uses it (is the orchestrator in the stack up to date?)")

	// Act: the first Pod writes a file.
	first := volumePod("volume-writer", id)
	c.startPod(ctx, t, namespace, first)
	written, err := c.exec(ctx, namespace, first.Name, "echo kept > /data/note && sync")
	require.NoError(t, err)
	require.True(t, written, "a non-root Pod in gVisor must be able to write to the Volume (fsGroup)")
	require.Eventually(t, func() bool { return status() == paasv1beta1.VolumePhaseBound }, volumeWait, 2*time.Second)

	// Act: the Pod goes away and another one takes the Volume over.
	pods := c.typed.CoreV1().Pods(namespace)
	require.NoError(t, pods.Delete(ctx, first.Name, metav1.DeleteOptions{}))
	require.Eventually(t, func() bool {
		_, err := pods.Get(ctx, first.Name, metav1.GetOptions{})
		return apierrors.IsNotFound(err)
	}, volumeWait, time.Second, "the first Pod did not terminate")
	second := volumePod("volume-reader", id)
	c.startPod(ctx, t, namespace, second)

	// Assert
	kept, err := c.exec(ctx, namespace, second.Name, "grep -qx kept /data/note")
	require.NoError(t, err)
	require.True(t, kept, "the file written by the first Pod must still be there")
}

// A Volume pins its Application to one replica; the Application Service refuses anything else.
func TestVolume_ApplicationWithAVolumeCannotScaleOut(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := c.ctrl.List(ctx, &paasv1beta1.VolumeList{}, client.Limit(1)); err != nil {
		t.Skipf("Volume CRD (volumes.paas.dev) is not installed: %v", err)
	}

	// Arrange
	projectID, environmentID := c.environmentIDs(ctx, t)
	dir := staticDirectory{info: envensure.Info{ID: environmentID, ProjectID: projectID, Name: "Production"}}
	view, err := application.NewVolumeService(c.ctrl, dir).CreateVolume(ctx, application.VolumeCreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, Name: "data", SizeGB: 1,
	})
	require.NoError(t, err)

	// Act
	_, err = application.NewService(c.ctrl, dir).CreateApplication(ctx, application.CreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, DisplayName: "scaled", Kind: paasv1beta1.ApplicationKindWeb, Name: "scaled",
		Scaling: &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 2},
		Volumes: []paasv1beta1.VolumeMount{{VolumeRef: view.Volume.Name, MountPath: "/data"}},
	})

	// Assert
	require.ErrorIs(t, err, application.ErrInvalidArgument)
}

// The Kind StorageClass cannot expand volumes (allowVolumeExpansion: false). Growing a Volume
// there must be reported on the Volume as ResizeFailed, not turn it Failed, and the claim keeps
// its size. Expansion itself needs a StorageClass that allows it (a real cluster).
func TestVolume_ExpansionTheStorageClassRefusesIsReported(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := c.ctrl.List(ctx, &paasv1beta1.VolumeList{}, client.Limit(1)); err != nil {
		t.Skipf("Volume CRD (volumes.paas.dev) is not installed: %v", err)
	}

	// Arrange
	projectID, environmentID := c.environmentIDs(ctx, t)
	namespace := paasv1beta1.NamespaceName(environmentID)
	dir := staticDirectory{info: envensure.Info{ID: environmentID, ProjectID: projectID, Name: "Production"}}
	volumes := application.NewVolumeService(c.ctrl, dir)
	view, err := volumes.CreateVolume(ctx, application.VolumeCreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, Name: "grow", SizeGB: 1,
	})
	require.NoError(t, err)
	key := client.ObjectKey{Namespace: namespace, Name: view.Volume.Name}
	require.Eventually(t, func() bool {
		var pvc corev1.PersistentVolumeClaim
		return c.ctrl.Get(ctx, key, &pvc) == nil
	}, volumeWait, 2*time.Second, "the claim should exist")

	// Act
	var vol paasv1beta1.Volume
	require.NoError(t, c.ctrl.Get(ctx, key, &vol))
	vol.Spec.SizeGB = 2
	require.NoError(t, c.ctrl.Update(ctx, &vol))

	// Assert
	require.Eventually(t, func() bool {
		var got paasv1beta1.Volume
		if c.ctrl.Get(ctx, key, &got) != nil {
			return false
		}
		for _, cond := range got.Status.Conditions {
			if cond.Type == paasv1beta1.ConditionVolumeReady && cond.Reason == "ResizeFailed" {
				return got.Status.Phase != paasv1beta1.VolumePhaseFailed
			}
		}
		return false
	}, volumeWait, 2*time.Second, "the refused expansion should be reported as ResizeFailed")
}
