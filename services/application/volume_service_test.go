package application_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/workloadid"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
)

const testVolumeID = "vol-aaaaaaaaaa"

func newVolumeService(c client.Client) *application.VolumeService {
	return application.NewVolumeService(c, newDirectory())
}

func volumeInput(name string, sizeGB int32) application.VolumeCreateInput {
	return application.VolumeCreateInput{ProjectID: testProject, EnvironmentID: testEnvID, Name: name, SizeGB: sizeGB}
}

func existingVolume(id, name string, sizeGB int32, protected bool) *paasv1beta1.Volume {
	return &paasv1beta1.Volume{
		Name: id, Namespace: testNS,
		Labels: map[string]string{paasv1beta1.LabelProjectID: testProject, paasv1beta1.LabelEnvironmentID: testEnvID, paasv1beta1.LabelName: name},
		Spec:   paasv1beta1.VolumeSpec{Name: name, DisplayName: name, SizeGB: sizeGB, DeletionProtection: protected},
	}
}

func TestVolumeService_CreateVolume_CreatesAProtectedVolumeInTheEnvironmentNamespace(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))

	// Act
	view, err := newVolumeService(c).CreateVolume(context.Background(), volumeInput("data", 5))

	// Assert
	require.NoError(t, err)
	require.True(t, workloadid.Valid(workloadid.Volume, view.Volume.Name), "id %q", view.Volume.Name)
	require.Equal(t, testNS, view.Volume.Namespace)
	require.Equal(t, testProject, view.Volume.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, testEnvID, view.Volume.Labels[paasv1beta1.LabelEnvironmentID])
	require.Equal(t, view.Volume.Name, view.Volume.Labels[paasv1beta1.LabelVolumeID])
	require.Equal(t, "data", view.Volume.Spec.DisplayName, "display name defaults to the name")
	require.True(t, view.Volume.Spec.DeletionProtection, "protection is on unless turned off")
	var stored paasv1beta1.Volume
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: view.Volume.Name}, &stored))
	require.Equal(t, int32(5), stored.Spec.SizeGB)
}

func TestVolumeService_CreateVolume_HonoursAnExplicitFalseProtection(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	in := volumeInput("scratch", 1)
	off := false
	in.DeletionProtection = &off

	// Act
	view, err := newVolumeService(c).CreateVolume(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.False(t, view.Volume.Spec.DeletionProtection)
}

func TestVolumeService_CreateVolume_RejectsInvalidInput(t *testing.T) {
	cases := map[string]application.VolumeCreateInput{
		"zero size":         volumeInput("data", 0),
		"size over the cap": volumeInput("data", application.MaxVolumeSizeGB+1),
		"uppercase name":    volumeInput("Data", 1),
		"empty name":        volumeInput("", 1),
		"missing project":   {EnvironmentID: testEnvID, Name: "data", SizeGB: 1},
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject))

			// Act
			_, err := newVolumeService(c).CreateVolume(context.Background(), in)

			// Assert
			require.ErrorIs(t, err, application.ErrInvalidArgument)
		})
	}
}

func TestVolumeService_CreateVolume_RejectsATakenName(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingVolume(testVolumeID, "data", 1, true))

	// Act
	_, err := newVolumeService(c).CreateVolume(context.Background(), volumeInput("data", 1))

	// Assert
	require.ErrorIs(t, err, application.ErrNameTaken)
}

func TestVolumeService_CreateVolume_StopsAtTheEnvironmentCapacity(t *testing.T) {
	// Arrange: 40 GiB already, so another 10 fits and the one after does not.
	objs := []client.Object{readyEnvironment(testProject)}
	for i, id := range []string{"vol-aaaaaaaaa1", "vol-aaaaaaaaa2", "vol-aaaaaaaaa3", "vol-aaaaaaaaa4"} {
		objs = append(objs, existingVolume(id, "v"+string(rune('a'+i)), 10, true))
	}
	svc := newVolumeService(newClient(t, objs...))

	// Act
	_, errFits := svc.CreateVolume(context.Background(), volumeInput("fits", 10))
	_, errOver := svc.CreateVolume(context.Background(), volumeInput("over", 1))

	// Assert
	require.NoError(t, errFits)
	require.ErrorIs(t, errOver, application.ErrVolumeQuotaExceeded)
}

func TestVolumeService_GetVolume_HidesAnotherProjectsEnvironment(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment("proj-other"), existingVolume(testVolumeID, "data", 1, true))

	// Act
	_, err := newVolumeService(c).GetVolume(context.Background(), testProject, testEnvID, testVolumeID)

	// Assert
	require.ErrorIs(t, err, application.ErrVolumeNotFound)
}

func TestVolumeService_GetVolume_ListsTheWorkloadsThatMountIt(t *testing.T) {
	// Arrange
	app := &paasv1beta1.Application{Name: "app-bbbbbbbbbb", Namespace: testNS, Spec: paasv1beta1.ApplicationSpec{
		Volumes: []paasv1beta1.VolumeMount{{VolumeRef: testVolumeID, MountPath: "/data"}},
	}}
	job := existingJob(testJobID, func(s *paasv1beta1.JobSpec) {
		s.Volumes = []paasv1beta1.VolumeMount{{VolumeRef: testVolumeID, MountPath: "/data"}}
	})
	c := newClient(t, readyEnvironment(testProject), existingVolume(testVolumeID, "data", 1, true), app, job)

	// Act
	view, err := newVolumeService(c).GetVolume(context.Background(), testProject, testEnvID, testVolumeID)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"app-bbbbbbbbbb", testJobID}, view.UsedBy)
}

func TestVolumeService_ListVolumes_PagesInIDOrder(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject),
		existingVolume("vol-aaaaaaaaa1", "one", 1, true), existingVolume("vol-aaaaaaaaa2", "two", 1, true), existingVolume("vol-aaaaaaaaa3", "three", 1, true))
	svc := newVolumeService(c)

	// Act
	first, next, err := svc.ListVolumes(context.Background(), testProject, testEnvID, "", 2, "")
	require.NoError(t, err)
	second, last, err := svc.ListVolumes(context.Background(), testProject, testEnvID, "", 2, next)

	// Assert
	require.NoError(t, err)
	require.Len(t, first, 2)
	require.Equal(t, "vol-aaaaaaaaa1", first[0].Volume.Name)
	require.NotEmpty(t, next)
	require.Len(t, second, 1)
	require.Equal(t, "vol-aaaaaaaaa3", second[0].Volume.Name)
	require.Empty(t, last)
}

func TestVolumeService_ListVolumes_FiltersByName(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingVolume("vol-aaaaaaaaa1", "one", 1, true), existingVolume("vol-aaaaaaaaa2", "two", 1, true))

	// Act
	got, _, err := newVolumeService(c).ListVolumes(context.Background(), testProject, testEnvID, "two", 0, "")

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "vol-aaaaaaaaa2", got[0].Volume.Name)
}

func TestVolumeService_DeleteVolume_RefusesWhileProtected(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingVolume(testVolumeID, "data", 1, true))

	// Act
	err := newVolumeService(c).DeleteVolume(context.Background(), testProject, testEnvID, testVolumeID)

	// Assert
	require.ErrorIs(t, err, application.ErrVolumeProtected)
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testVolumeID}, &paasv1beta1.Volume{}))
}

func TestVolumeService_DeleteVolume_RefusesWhileAWorkloadMountsIt(t *testing.T) {
	// Arrange: protection is off, so only the mount can stop the delete.
	app := &paasv1beta1.Application{Name: "app-bbbbbbbbbb", Namespace: testNS, Spec: paasv1beta1.ApplicationSpec{
		Volumes: []paasv1beta1.VolumeMount{{VolumeRef: testVolumeID, MountPath: "/data"}},
	}}
	c := newClient(t, readyEnvironment(testProject), existingVolume(testVolumeID, "data", 1, false), app)

	// Act
	err := newVolumeService(c).DeleteVolume(context.Background(), testProject, testEnvID, testVolumeID)

	// Assert
	require.ErrorIs(t, err, application.ErrVolumeInUse)
	require.Contains(t, err.Error(), "app-bbbbbbbbbb")
}

func TestVolumeService_DeleteVolume_DeletesAnUnprotectedUnusedVolume(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingVolume(testVolumeID, "data", 1, false))

	// Act
	err := newVolumeService(c).DeleteVolume(context.Background(), testProject, testEnvID, testVolumeID)

	// Assert
	require.NoError(t, err)
	err = c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testVolumeID}, &paasv1beta1.Volume{})
	require.True(t, client.IgnoreNotFound(err) == nil && err != nil, "volume must be gone, got %v", err)
}

// updateVolume reads the Volume for its etag and applies the masked fields of change.
func updateVolume(t *testing.T, svc *application.VolumeService, change *applicationv1.Volume, paths ...string) (*application.VolumeView, error) {
	t.Helper()
	cur, err := svc.GetVolume(context.Background(), testProject, testEnvID, testVolumeID)
	require.NoError(t, err)
	if change.Etag == "" {
		change.Etag = etag.FromResourceVersion(cur.Volume.ResourceVersion)
	}
	return svc.UpdateVolume(context.Background(), application.VolumeUpdateInput{
		ProjectID: testProject, EnvironmentID: testEnvID, VolumeID: testVolumeID,
		Resource: change, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
	})
}

func TestVolumeService_UpdateVolume_GrowsTheVolumeAndTogglesProtection(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingVolume(testVolumeID, "data", 2, true))

	// Act
	view, err := updateVolume(t, newVolumeService(c), &applicationv1.Volume{SizeGb: 6, DeletionProtection: false}, "size_gb", "deletion_protection")

	// Assert
	require.NoError(t, err)
	require.Equal(t, int32(6), view.Volume.Spec.SizeGB)
	require.False(t, view.Volume.Spec.DeletionProtection)
}

func TestVolumeService_UpdateVolume_RejectsShrinkingAndOversize(t *testing.T) {
	cases := map[string]struct {
		size int32
		want error
	}{
		"shrink":               {1, application.ErrInvalidArgument},
		"over the one cap":     {application.MaxVolumeSizeGB + 1, application.ErrInvalidArgument},
		"over the environment": {10, application.ErrVolumeQuotaExceeded},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange: 2 GiB here plus 45 GiB elsewhere leaves room for at most 5 more.
			objs := []client.Object{readyEnvironment(testProject), existingVolume(testVolumeID, "data", 2, true)}
			for i, id := range []string{"vol-aaaaaaaaa1", "vol-aaaaaaaaa2", "vol-aaaaaaaaa3", "vol-aaaaaaaaa4", "vol-aaaaaaaaa5"} {
				size := int32(10)
				if i == 4 {
					size = 5
				}
				objs = append(objs, existingVolume(id, "v"+string(rune('a'+i)), size, true))
			}
			svc := newVolumeService(newClient(t, objs...))

			// Act
			_, err := updateVolume(t, svc, &applicationv1.Volume{SizeGb: tc.size}, "size_gb")

			// Assert
			require.ErrorIs(t, err, tc.want)
		})
	}
}

func TestVolumeService_UpdateVolume_RequiresAnEtagAndRefusesAStaleOne(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingVolume(testVolumeID, "data", 2, true))
	svc := newVolumeService(c)
	mask := &fieldmaskpb.FieldMask{Paths: []string{"size_gb"}}
	in := application.VolumeUpdateInput{ProjectID: testProject, EnvironmentID: testEnvID, VolumeID: testVolumeID, UpdateMask: mask}

	// Act
	in.Resource = &applicationv1.Volume{SizeGb: 3}
	_, errMissing := svc.UpdateVolume(context.Background(), in)
	in.Resource = &applicationv1.Volume{SizeGb: 3, Etag: "stale"}
	_, errStale := svc.UpdateVolume(context.Background(), in)

	// Assert
	require.ErrorIs(t, errMissing, etag.ErrRequired)
	require.ErrorIs(t, errStale, etag.ErrMismatch)
}

func TestVolumeService_UpdateVolume_RefusesToRenameAndToTouchOtherFields(t *testing.T) {
	// Arrange
	svc := newVolumeService(newClient(t, readyEnvironment(testProject), existingVolume(testVolumeID, "data", 2, true)))

	// Act
	_, errRename := updateVolume(t, svc, &applicationv1.Volume{Name: "other"}, "name")
	_, errField := updateVolume(t, svc, &applicationv1.Volume{CapacityGb: 9}, "capacity_gb")

	// Assert
	require.ErrorIs(t, errRename, fieldmask.ErrImmutable)
	require.ErrorIs(t, errField, application.ErrInvalidArgument)
}

func TestVolumeService_CreateVolume_ReportsNamespaceNotReady(t *testing.T) {
	// Arrange: the Environment CRD exists in Project Service but the Orchestrator has not made it.
	c := newClient(t)

	// Act
	_, err := newVolumeService(c).CreateVolume(context.Background(), volumeInput("data", 1))

	// Assert
	var notReady *envensure.NamespaceNotReadyError
	require.ErrorAs(t, err, &notReady)
}

// fakeVolumeQuota records the Volume units a service reserves or returns.
type fakeVolumeQuota struct {
	calls []quotaCall
	err   error
}

func (f *fakeVolumeQuota) ReserveVolumes(_ context.Context, projectID string, delta int) error {
	f.calls = append(f.calls, quotaCall{projectID, delta})
	return f.err
}

func TestVolumeService_ReservesOneUnitOnCreateAndReturnsItOnDelete(t *testing.T) {
	// Arrange
	quota := &fakeVolumeQuota{}
	c := newClient(t, readyEnvironment(testProject))
	svc := application.NewVolumeService(c, newDirectory(), application.WithVolumeQuota(quota))
	off := false
	in := volumeInput("data", 3)
	in.DeletionProtection = &off

	// Act
	view, err := svc.CreateVolume(context.Background(), in)
	require.NoError(t, err)
	errDelete := svc.DeleteVolume(context.Background(), testProject, testEnvID, view.Volume.Name)

	// Assert: the size does not weigh in, only the count.
	require.NoError(t, errDelete)
	require.Equal(t, []quotaCall{{testProject, 1}, {testProject, -1}}, quota.calls)
}

func TestVolumeService_CreateVolume_CreatesNothingWhenTheQuotaIsRefused(t *testing.T) {
	// Arrange
	quota := &fakeVolumeQuota{err: application.ErrQuotaExceeded}
	c := newClient(t, readyEnvironment(testProject))
	svc := application.NewVolumeService(c, newDirectory(), application.WithVolumeQuota(quota))

	// Act
	_, err := svc.CreateVolume(context.Background(), volumeInput("data", 1))

	// Assert
	require.ErrorIs(t, err, application.ErrQuotaExceeded)
	var list paasv1beta1.VolumeList
	require.NoError(t, c.List(context.Background(), &list))
	require.Empty(t, list.Items)
	_, retryErr := svc.CreateVolume(context.Background(), volumeInput("data", 1))
	require.ErrorIs(t, retryErr, application.ErrQuotaExceeded, "the name must not stay reserved, so the retry reaches the quota again rather than ErrNameTaken")
}

func TestVolumeService_CreateVolume_StopsAtTheProjectCount(t *testing.T) {
	// Arrange: the Project already has the most it may, spread over two Environments.
	objs := []client.Object{readyEnvironment(testProject)}
	for i := 0; i < application.MaxProjectVolumes; i++ {
		v := existingVolume("vol-"+string(rune('a'+i))+"aaaaaaaaa", "v"+string(rune('a'+i)), 1, true)
		if i%2 == 1 {
			v.Namespace = "env-other"
		}
		objs = append(objs, v)
	}
	svc := newVolumeService(newClient(t, objs...))

	// Act
	_, err := svc.CreateVolume(context.Background(), volumeInput("one-more", 1))

	// Assert
	require.ErrorIs(t, err, application.ErrVolumeQuotaExceeded)
}

func TestEnvironmentDeleter_RefusesWhileAProtectedVolumeRemains(t *testing.T) {
	// Arrange
	protected := existingVolume("vol-aaaaaaaaaa", "keep", 1, true)
	protected.Namespace = "env-e1"
	open := existingVolume("vol-bbbbbbbbbb", "scratch", 1, false)
	open.Namespace = "env-e1"
	c := environmentFakeClient(t, environmentCRD("e1", "p1"), protected, open)
	d := application.NewEnvironmentDeleter(c)

	// Act
	err := d.DeleteEnvironment(context.Background(), "p1", "e1")

	// Assert
	require.ErrorIs(t, err, application.ErrEnvironmentHasProtectedVolume)
	require.Contains(t, err.Error(), "vol-aaaaaaaaaa")
	require.NotContains(t, err.Error(), "vol-bbbbbbbbbb")
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: "env-e1"}, &paasv1beta1.Environment{}))
}

func TestEnvironmentDeleter_ReturnsTheVolumeQuotaOfItsVolumes(t *testing.T) {
	// Arrange
	quota := &fakeVolumeQuota{}
	a, b, other := existingVolume("vol-aaaaaaaaaa", "a", 1, false), existingVolume("vol-bbbbbbbbbb", "b", 1, false), existingVolume("vol-cccccccccc", "c", 1, true)
	a.Namespace, b.Namespace, other.Namespace = "env-e1", "env-e1", "env-e2"
	c := environmentFakeClient(t, environmentCRD("e1", "p1"), a, b, other)
	d := application.NewEnvironmentDeleter(c, application.WithEnvironmentVolumeQuota(quota))

	// Act
	err := d.DeleteEnvironment(context.Background(), "p1", "e1")

	// Assert: only e1's two Volumes are returned, in one call; the protected one in e2 is not e1's business.
	require.NoError(t, err)
	require.Equal(t, []quotaCall{{"p1", -2}}, quota.calls)
}

func TestVolumeService_CreateVolume_DefaultsToReadWriteOnce(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))

	// Act
	view, err := newVolumeService(c).CreateVolume(context.Background(), volumeInput("data", 1))

	// Assert
	require.NoError(t, err)
	require.Equal(t, paasv1beta1.VolumeAccessModeReadWriteOnce, view.Volume.Spec.AccessMode)
}

func TestVolumeService_CreateVolume_CreatesAReadWriteManyVolumeWhenRWXIsEnabled(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	svc := application.NewVolumeService(c, newDirectory(), application.WithVolumeRWX(true))
	in := volumeInput("shared", 2)
	in.AccessMode = paasv1beta1.VolumeAccessModeReadWriteMany

	// Act
	view, err := svc.CreateVolume(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, paasv1beta1.VolumeAccessModeReadWriteMany, view.Volume.Spec.AccessMode)
	var stored paasv1beta1.Volume
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: view.Volume.Name}, &stored))
	require.Equal(t, paasv1beta1.VolumeAccessModeReadWriteMany, stored.Spec.AccessMode)
}

func TestVolumeService_CreateVolume_RefusesReadWriteManyWhenRWXIsNotEnabled(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	in := volumeInput("shared", 2)
	in.AccessMode = paasv1beta1.VolumeAccessModeReadWriteMany

	// Act
	_, err := newVolumeService(c).CreateVolume(context.Background(), in)

	// Assert
	require.ErrorIs(t, err, application.ErrRWXNotEnabled)
	var list paasv1beta1.VolumeList
	require.NoError(t, c.List(context.Background(), &list))
	require.Empty(t, list.Items, "nothing is created and no name stays reserved")
}

func TestVolumeService_CreateVolume_RejectsAnUnknownAccessMode(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	in := volumeInput("data", 1)
	in.AccessMode = "ReadOnlyMany"

	// Act
	_, err := application.NewVolumeService(c, newDirectory(), application.WithVolumeRWX(true)).CreateVolume(context.Background(), in)

	// Assert
	require.ErrorIs(t, err, application.ErrInvalidArgument)
}

func TestVolumeService_UpdateVolume_CannotChangeTheAccessMode(t *testing.T) {
	// Arrange
	vol := existingVolume(testVolumeID, "data", 1, false)
	c := newClient(t, readyEnvironment(testProject), vol)
	svc := newVolumeService(c)
	view, err := svc.GetVolume(context.Background(), testProject, testEnvID, testVolumeID)
	require.NoError(t, err)
	current := &applicationv1.Volume{Etag: view.Volume.ResourceVersion}

	// Act
	_, err = svc.UpdateVolume(context.Background(), application.VolumeUpdateInput{
		ProjectID: testProject, EnvironmentID: testEnvID, VolumeID: testVolumeID,
		Resource:   &applicationv1.Volume{AccessMode: applicationv1.VolumeAccessMode_VOLUME_ACCESS_MODE_READ_WRITE_MANY, Etag: current.Etag},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"accessMode"}},
	})

	// Assert
	require.Error(t, err)
}

func TestVolumeService_DeleteVolume_IsRefusedWhileAWorkspaceShowsIt(t *testing.T) {
	// Arrange
	ws := &paasv1beta1.Workspace{Spec: paasv1beta1.WorkspaceSpec{}}
	ws.Name, ws.Namespace = "ws-aaaaaaaaaa", testNS
	ws.Spec.Volumes = []paasv1beta1.WorkspaceVolumeMount{
		{VolumeRef: testVolumeID, MountPath: "/a", SubPath: "tasks/t"}, {VolumeRef: testVolumeID, MountPath: "/b", SubPath: "shared", ReadOnly: true},
	}
	c := newClient(t, readyEnvironment(testProject), existingVolume(testVolumeID, "data", 1, false), ws)

	// Act
	err := newVolumeService(c).DeleteVolume(context.Background(), testProject, testEnvID, testVolumeID)

	// Assert
	require.ErrorIs(t, err, application.ErrVolumeInUse)
	require.Contains(t, err.Error(), "ws-aaaaaaaaaa")
}

// A Volume keeps its finalizer until its claim is gone, so it can be asked to be deleted again.
func TestVolumeService_DeleteVolume_ReturnsTheUnitOnlyOnce(t *testing.T) {
	// Arrange
	quota := &fakeVolumeQuota{}
	held := existingVolume(testVolumeID, "data", 1, false)
	held.Finalizers = []string{paasv1beta1.VolumeFinalizer}
	svc := application.NewVolumeService(newClient(t, readyEnvironment(testProject), held), newDirectory(), application.WithVolumeQuota(quota))

	// Act
	first := svc.DeleteVolume(context.Background(), testProject, testEnvID, testVolumeID)
	second := svc.DeleteVolume(context.Background(), testProject, testEnvID, testVolumeID)

	// Assert
	require.NoError(t, first)
	require.NoError(t, second)
	require.Equal(t, []quotaCall{{testProject, -1}}, quota.calls)
}

// Two calls can both read the Volume before either deletes it.
func TestVolumeService_DeleteVolume_ReturnsNothingWhenAnotherCallDeletedItFirst(t *testing.T) {
	for name, finalizers := range map[string][]string{"already gone": nil, "being deleted": {paasv1beta1.VolumeFinalizer}} {
		t.Run(name, func(t *testing.T) {
			// Arrange: the other call deletes it just before this one does.
			quota := &fakeVolumeQuota{}
			volume := existingVolume(testVolumeID, "data", 1, false)
			volume.Finalizers = finalizers
			raced := false
			c := interceptor.NewClient(newClient(t, readyEnvironment(testProject), volume).(client.WithWatch), interceptor.Funcs{
				Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
					if !raced {
						raced = true
						require.NoError(t, c.Delete(ctx, obj.DeepCopyObject().(client.Object)))
					}
					return c.Delete(ctx, obj, opts...)
				},
			})
			svc := application.NewVolumeService(c, newDirectory(), application.WithVolumeQuota(quota))

			// Act
			err := svc.DeleteVolume(context.Background(), testProject, testEnvID, testVolumeID)

			// Assert
			require.NoError(t, err)
			require.Empty(t, quota.calls)
		})
	}
}

// Its unit was returned when it was deleted.
func TestEnvironmentDeleter_DoesNotReturnTheQuotaOfADeletedVolumeAgain(t *testing.T) {
	// Arrange
	quota := &fakeVolumeQuota{}
	kept, deleted := existingVolume("vol-aaaaaaaaaa", "a", 1, false), existingVolume("vol-bbbbbbbbbb", "b", 1, false)
	kept.Namespace, deleted.Namespace = "env-e1", "env-e1"
	deleted.Finalizers = []string{paasv1beta1.VolumeFinalizer}
	c := environmentFakeClient(t, environmentCRD("e1", "p1"), kept, deleted)
	require.NoError(t, c.Delete(context.Background(), deleted))

	// Act
	err := application.NewEnvironmentDeleter(c, application.WithEnvironmentVolumeQuota(quota)).DeleteEnvironment(context.Background(), "p1", "e1")

	// Assert
	require.NoError(t, err)
	require.Equal(t, []quotaCall{{"p1", -1}}, quota.calls)
}
