package e2e

import (
	"context"
	"fmt"
	"testing"
	"uuid"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	projectdbtest "github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
	"github.com/lon9/minerva/services/orchestrator"
)

// ReserveVolumes sends Volume units straight to Project Service's real project_quotas table, so
// the migration's kind CHECK is part of the flow.
func (r quotaRepoReserver) ReserveVolumes(ctx context.Context, projectID string, delta int) error {
	_, err := r.quotas.Reserve(ctx, projectID, projectrepo.QuotaKindVolume, delta)
	return err
}

// volumeHarness is a real kube-apiserver with the real CRDs (CEL included), an Environment
// readied by the real Environment reconciler, the real VolumeReconciler, and the Application
// Service's Volume and Application operations over them with the real quota table. Only the
// storage provisioner is missing: envtest has none, so a PVC stays Pending as it does on a
// WaitForFirstConsumer class before its first Pod.
type volumeHarness struct {
	kube          client.Client
	volumes       *application.VolumeService
	apps          *application.Service
	deleter       *application.EnvironmentDeleter
	reconciler    *orchestrator.VolumeReconciler
	quotas        *projectrepo.QuotaRepository
	projectID     string
	environmentID string
	namespace     string
}

func newVolumeHarness(t *testing.T) *volumeHarness {
	t.Helper()
	ctx := context.Background()
	kube := startEnvironmentEnvtest(t)

	pool := projectdbtest.NewPostgres(t)
	quotas := projectrepo.NewQuotaRepository(pool)
	project, err := projectrepo.NewProjectRepository(pool).Create(ctx, "volume-e2e", "creator", "org-1")
	require.NoError(t, err)

	environmentID := uuid.New().String()
	env := &paasv1beta1.Environment{
		Name:   paasv1beta1.NamespaceName(environmentID),
		Labels: map[string]string{paasv1beta1.LabelProjectID: project.ID},
		Spec:   paasv1beta1.EnvironmentSpec{ProjectID: project.ID, EnvironmentID: environmentID},
	}
	require.NoError(t, kube.Create(ctx, env))
	envReconciler := &orchestrator.EnvironmentReconciler{Client: kube, Config: orchestratorConfig()}
	_, err = envReconciler.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(env)})
	require.NoError(t, err)

	reserver := quotaRepoReserver{quotas: quotas}
	dir := staticEnvironments{info: envensure.Info{ID: environmentID, ProjectID: project.ID, Name: "Prod"}}
	return &volumeHarness{
		kube:       kube,
		volumes:    application.NewVolumeService(kube, dir, application.WithVolumeQuota(reserver)),
		apps:       application.NewService(kube, dir),
		deleter:    application.NewEnvironmentDeleter(kube, application.WithEnvironmentVolumeQuota(reserver)),
		reconciler: &orchestrator.VolumeReconciler{Client: kube, Config: orchestratorConfig()},
		quotas:     quotas,
		projectID:  project.ID, environmentID: environmentID, namespace: paasv1beta1.NamespaceName(environmentID),
	}
}

func (h *volumeHarness) create(name string, sizeGB int32) (*application.VolumeView, error) {
	return h.volumes.CreateVolume(context.Background(), application.VolumeCreateInput{
		ProjectID: h.projectID, EnvironmentID: h.environmentID, Name: name, SizeGB: sizeGB,
	})
}

func (h *volumeHarness) reconcileVolume(t *testing.T, id string) {
	t.Helper()
	_, err := h.reconciler.Reconcile(context.Background(), reconcile.Request{NamespacedName: client.ObjectKey{Namespace: h.namespace, Name: id}})
	require.NoError(t, err)
}

func (h *volumeHarness) get(t *testing.T, id string) paasv1beta1.Volume {
	t.Helper()
	view, err := h.volumes.GetVolume(context.Background(), h.projectID, h.environmentID, id)
	require.NoError(t, err)
	return view.Volume
}

func (h *volumeHarness) reserved(t *testing.T) int {
	t.Helper()
	n, err := h.quotas.Reserved(context.Background(), h.projectID, projectrepo.QuotaKindVolume)
	require.NoError(t, err)
	return n
}

func (h *volumeHarness) setProtection(t *testing.T, id string, on bool) {
	t.Helper()
	_, err := h.volumes.UpdateVolume(context.Background(), application.VolumeUpdateInput{
		ProjectID: h.projectID, EnvironmentID: h.environmentID, VolumeID: id,
		Resource:   &applicationv1.Volume{DeletionProtection: on, Etag: etag.FromResourceVersion(h.get(t, id).ResourceVersion)},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"deletion_protection"}},
	})
	require.NoError(t, err)
}

// releasePVCProtection stands in for the controller envtest lacks: the apiserver's
// StorageObjectInUseProtection plugin puts a finalizer on every PVC and the PVC protection
// controller is what removes it.
func (h *volumeHarness) releasePVCProtection(t *testing.T, id string) {
	t.Helper()
	var pvc corev1.PersistentVolumeClaim
	require.NoError(t, h.kube.Get(context.Background(), client.ObjectKey{Namespace: h.namespace, Name: id}, &pvc))
	pvc.Finalizers = nil
	require.NoError(t, h.kube.Update(context.Background(), &pvc))
}

func (h *volumeHarness) createApp(name string, mounts ...paasv1beta1.VolumeMount) (*paasv1beta1.Application, error) {
	return h.apps.CreateApplication(context.Background(), application.CreateInput{
		ProjectID: h.projectID, EnvironmentID: h.environmentID, DisplayName: name,
		Kind: paasv1beta1.ApplicationKindWeb, Name: name, Volumes: mounts,
	})
}

func TestVolumeLifecycle_createMountProtectDeleteAndReclaim(t *testing.T) {
	// Arrange
	h := newVolumeHarness(t)
	ctx := context.Background()

	// Act: create. The Volume exists at once and one quota unit is reserved.
	created, err := h.create("data", 5)
	require.NoError(t, err)
	id := created.Volume.Name

	// Assert
	require.True(t, created.Volume.Spec.DeletionProtection, "protected unless asked otherwise")
	require.Equal(t, 1, h.reserved(t))

	// Act: the Orchestrator makes the PVC.
	h.reconcileVolume(t, id)

	// Assert: unused on a WaitForFirstConsumer class is Pending, not an error.
	var pvc corev1.PersistentVolumeClaim
	require.NoError(t, h.kube.Get(ctx, client.ObjectKey{Namespace: h.namespace, Name: id}, &pvc))
	require.Equal(t, []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, pvc.Spec.AccessModes)
	require.EqualValues(t, 5<<30, pvc.Spec.Resources.Requests.Storage().Value())
	got := h.get(t, id)
	require.Equal(t, paasv1beta1.VolumePhasePending, got.Status.Phase)
	require.Len(t, got.Status.Conditions, 1)
	require.Equal(t, "WaitingForFirstConsumer", got.Status.Conditions[0].Reason)

	// Act: an Application mounts it.
	app, err := h.createApp("web", paasv1beta1.VolumeMount{VolumeRef: id, MountPath: "/data"})
	require.NoError(t, err)

	// Assert: a second holder is refused, and so is more than one replica.
	_, err = h.createApp("other", paasv1beta1.VolumeMount{VolumeRef: id, MountPath: "/data"})
	require.ErrorIs(t, err, application.ErrVolumeInUse)
	_, err = h.apps.CreateApplication(ctx, application.CreateInput{
		ProjectID: h.projectID, EnvironmentID: h.environmentID, DisplayName: "scaled", Kind: paasv1beta1.ApplicationKindWeb, Name: "scaled",
		Scaling: &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 2},
		Volumes: []paasv1beta1.VolumeMount{{VolumeRef: id, MountPath: "/data"}},
	})
	require.ErrorIs(t, err, application.ErrInvalidArgument)

	// Act + Assert: protection and use each refuse the delete, separately.
	del := func() error { return h.volumes.DeleteVolume(ctx, h.projectID, h.environmentID, id) }
	require.ErrorIs(t, del(), application.ErrVolumeProtected)
	h.setProtection(t, id, false)
	require.ErrorIs(t, del(), application.ErrVolumeInUse)
	require.Equal(t, 1, h.reserved(t), "a refused delete keeps the unit")

	// Act: the Application lets go of the Volume.
	app.Spec.Volumes = nil
	require.NoError(t, h.kube.Update(ctx, app))
	require.NoError(t, del())

	// Assert: the unit is back at once; the finalizer holds the Volume until the PVC is gone.
	require.Zero(t, h.reserved(t))
	h.reconcileVolume(t, id)
	require.Equal(t, paasv1beta1.VolumePhaseDeleting, h.get(t, id).Status.Phase)
	h.releasePVCProtection(t, id)
	h.reconcileVolume(t, id)
	h.reconcileVolume(t, id)
	_, err = h.volumes.GetVolume(ctx, h.projectID, h.environmentID, id)
	require.ErrorIs(t, err, application.ErrVolumeNotFound)
}

func TestVolumeCreate_isEnforcedAgainstTheEnvironmentCapacityAndTheRealQuotaTable(t *testing.T) {
	// Arrange: the Environment holds 50GiB, so five full-size Volumes fit.
	h := newVolumeHarness(t)
	for i := range application.MaxEnvironmentVolumeGB / application.MaxVolumeSizeGB {
		_, err := h.create("v"+string(rune('a'+i)), application.MaxVolumeSizeGB)
		require.NoError(t, err)
	}

	// Act
	_, over := h.create("extra", 1)
	_, tooBig := h.create("huge", application.MaxVolumeSizeGB+1)
	_, duplicate := h.create("va", 1)

	// Assert
	require.ErrorIs(t, over, application.ErrVolumeQuotaExceeded)
	require.ErrorIs(t, tooBig, application.ErrInvalidArgument)
	require.Error(t, duplicate)
	require.Equal(t, 5, h.reserved(t), "refused creates reserve nothing")
}

func TestVolumeCreate_stopsAtTheProjectCountAgainstTheRealQuotaTable(t *testing.T) {
	// Arrange: 1GiB each, so the Environment capacity is not what stops the Project.
	h := newVolumeHarness(t)
	for i := range application.MaxProjectVolumes {
		_, err := h.create(fmt.Sprintf("v%02d", i), 1)
		require.NoError(t, err)
	}

	// Act
	_, over := h.create("one-more", 1)

	// Assert
	require.ErrorIs(t, over, application.ErrVolumeQuotaExceeded)
	require.Equal(t, application.MaxProjectVolumes, h.reserved(t), "the refused create reserves nothing")
}

func TestVolumeCreate_aCallerWithoutThePermissionCreatesNothing(t *testing.T) {
	// Arrange
	h := newVolumeHarness(t)
	server := application.NewServer(h.apps, authztest.NewDenyAllPermissionChecker(), application.WithVolumes(h.volumes))

	// Act
	_, err := server.CreateVolume(connecttest.WithRequest(t, context.Background(), asUser(&applicationv1.CreateVolumeRequest{
		ProjectId: h.projectID, EnvironmentId: h.environmentID, Name: "data", SizeGb: 5,
	})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	var list paasv1beta1.VolumeList
	require.NoError(t, h.kube.List(context.Background(), &list))
	require.Empty(t, list.Items)
	require.Zero(t, h.reserved(t))
}

func TestVolumeEnvironmentDeletion_isBlockedByProtectionAndReturnsTheUnitsOtherwise(t *testing.T) {
	// Arrange: a protected Volume in the Environment.
	h := newVolumeHarness(t)
	ctx := context.Background()
	created, err := h.create("data", 5)
	require.NoError(t, err)
	envKey := client.ObjectKey{Name: paasv1beta1.NamespaceName(h.environmentID)}

	// Act: deleting the Environment would destroy the data without passing DeleteVolume's check.
	blocked := h.deleter.DeleteEnvironment(ctx, h.projectID, h.environmentID)

	// Assert
	require.ErrorIs(t, blocked, application.ErrEnvironmentHasProtectedVolume)
	require.NoError(t, h.kube.Get(ctx, envKey, &paasv1beta1.Environment{}))
	require.Equal(t, 1, h.reserved(t))

	// Act: the owner turns protection off.
	h.setProtection(t, created.Volume.Name, false)
	require.NoError(t, h.deleter.DeleteEnvironment(ctx, h.projectID, h.environmentID))

	// Assert: the Environment is on its way out and the unit is back.
	var env paasv1beta1.Environment
	err = h.kube.Get(ctx, envKey, &env)
	require.True(t, apierrors.IsNotFound(err) || !env.DeletionTimestamp.IsZero())
	require.Zero(t, h.reserved(t))
}

func TestVolumeProjectDeletion_removesAProtectedVolumeAndReturnsItsUnit(t *testing.T) {
	// Arrange: a protected Volume, which would hold back the Environment's own deletion.
	h := newVolumeHarness(t)
	ctx := context.Background()
	_, err := h.create("data", 5)
	require.NoError(t, err)
	projectDeleter := application.NewProjectEnvironmentDeleter(h.kube, h.deleter)

	// Act
	_, err = projectDeleter.DeleteProjectEnvironments(ctx, h.projectID)

	// Assert
	require.NoError(t, err)
	var env paasv1beta1.Environment
	err = h.kube.Get(ctx, client.ObjectKey{Name: paasv1beta1.NamespaceName(h.environmentID)}, &env)
	require.True(t, apierrors.IsNotFound(err) || !env.DeletionTimestamp.IsZero())
	require.Zero(t, h.reserved(t))
}
