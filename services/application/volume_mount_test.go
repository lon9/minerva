package application_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
)

func mount(volumeID, path string) paasv1beta1.VolumeMount {
	return paasv1beta1.VolumeMount{VolumeRef: volumeID, MountPath: path}
}

func volumeObjects(extra ...client.Object) []client.Object {
	return append([]client.Object{readyEnvironment(testProject), existingVolume(testVolumeID, "data", 1, true)}, extra...)
}

// --- Application ---

func TestService_CreateApplication_MountsAVolume(t *testing.T) {
	// Arrange
	c := newClient(t, volumeObjects()...)
	in := createInput()
	in.Volumes = []paasv1beta1.VolumeMount{mount(testVolumeID, "/data")}

	// Act
	app, err := newService(c, newDirectory()).CreateApplication(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, in.Volumes, app.Spec.Volumes)
}

func TestService_CreateApplication_RejectsBadMounts(t *testing.T) {
	cases := map[string]struct {
		mounts []paasv1beta1.VolumeMount
		want   error
	}{
		"missing volume":       {[]paasv1beta1.VolumeMount{mount("vol-zzzzzzzzzz", "/data")}, application.ErrVolumeNotFound},
		"malformed id":         {[]paasv1beta1.VolumeMount{mount("nope", "/data")}, application.ErrInvalidArgument},
		"relative path":        {[]paasv1beta1.VolumeMount{mount(testVolumeID, "data")}, application.ErrInvalidArgument},
		"root":                 {[]paasv1beta1.VolumeMount{mount(testVolumeID, "/")}, application.ErrInvalidArgument},
		"dotdot":               {[]paasv1beta1.VolumeMount{mount(testVolumeID, "/data/../etc")}, application.ErrInvalidArgument},
		"proc":                 {[]paasv1beta1.VolumeMount{mount(testVolumeID, "/proc")}, application.ErrInvalidArgument},
		"below etc":            {[]paasv1beta1.VolumeMount{mount(testVolumeID, "/etc/app")}, application.ErrInvalidArgument},
		"var run":              {[]paasv1beta1.VolumeMount{mount(testVolumeID, "/var/run/x")}, application.ErrInvalidArgument},
		"same volume twice":    {[]paasv1beta1.VolumeMount{mount(testVolumeID, "/a"), mount(testVolumeID, "/b")}, application.ErrInvalidArgument},
		"same path twice":      {[]paasv1beta1.VolumeMount{mount(testVolumeID, "/a"), mount("vol-bbbbbbbbbb", "/a")}, application.ErrInvalidArgument},
		"var is not forbidden": {[]paasv1beta1.VolumeMount{mount(testVolumeID, "/var/data")}, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, volumeObjects(existingVolume("vol-bbbbbbbbbb", "other", 1, true))...)
			in := createInput()
			in.Volumes = tc.mounts

			// Act
			_, err := newService(c, newDirectory()).CreateApplication(context.Background(), in)

			// Assert
			if tc.want == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tc.want)
		})
	}
}

func TestService_CreateApplication_RejectsMoreThanOneReplicaWithAVolume(t *testing.T) {
	cases := map[string]*paasv1beta1.ScalingPolicy{
		"max 3":       {MinReplicas: 1, MaxReplicas: 3},
		"min 2":       {MinReplicas: 2, MaxReplicas: 2},
		"exactly one": {MinReplicas: 1, MaxReplicas: 1},
	}
	for name, scaling := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, volumeObjects()...)
			in := createInput()
			in.Volumes = []paasv1beta1.VolumeMount{mount(testVolumeID, "/data")}
			in.Scaling = scaling

			// Act
			_, err := newService(c, newDirectory()).CreateApplication(context.Background(), in)

			// Assert
			if scaling.MaxReplicas == 1 {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, application.ErrInvalidArgument)
		})
	}
}

func TestService_CreateApplication_RejectsAVolumeAnotherWorkloadHolds(t *testing.T) {
	// Arrange
	holder := existingApplication("app-bbbbbbbbbb", "holder")
	holder.Spec.Volumes = []paasv1beta1.VolumeMount{mount(testVolumeID, "/data")}
	job := existingJob(testJobID, func(s *paasv1beta1.JobSpec) { s.Volumes = []paasv1beta1.VolumeMount{mount("vol-bbbbbbbbbb", "/data")} })
	cases := map[string][]client.Object{
		"held by an Application": volumeObjects(holder),
		"held by a Job":          volumeObjects(job, existingVolume("vol-bbbbbbbbbb", "other", 1, true)),
	}
	for name, objs := range cases {
		t.Run(name, func(t *testing.T) {
			c := newClient(t, objs...)
			in := createInput()
			in.Volumes = []paasv1beta1.VolumeMount{mount(testVolumeID, "/data"), mount("vol-bbbbbbbbbb", "/other")}
			if name == "held by an Application" {
				in.Volumes = in.Volumes[:1]
			}

			// Act
			_, err := newService(c, newDirectory()).CreateApplication(context.Background(), in)

			// Assert
			require.ErrorIs(t, err, application.ErrVolumeInUse)
		})
	}
}

func TestService_UpdateApplication_AttachesAndDetachesVolumes(t *testing.T) {
	// Arrange
	app := existingApplication("app-aaaaaaaaaa", "web")
	c := newClient(t, volumeObjects(app)...)
	s := newService(c, newDirectory())

	// Act
	attached, errAttach := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa",
		&applicationv1.Application{Volumes: []*applicationv1.VolumeMount{{VolumeId: testVolumeID, MountPath: "/data"}}}, "volumes"))
	detached, errDetach := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa", &applicationv1.Application{}, "volumes"))

	// Assert
	require.NoError(t, errAttach)
	require.Equal(t, []paasv1beta1.VolumeMount{mount(testVolumeID, "/data")}, attached.Spec.Volumes)
	require.NoError(t, errDetach)
	require.Empty(t, detached.Spec.Volumes)
}

func TestService_UpdateApplication_KeepsTheSingleReplicaRuleForAnApplicationWithAVolume(t *testing.T) {
	// Arrange
	app := existingApplication("app-aaaaaaaaaa", "web")
	app.Spec.Volumes = []paasv1beta1.VolumeMount{mount(testVolumeID, "/data")}
	c := newClient(t, volumeObjects(app, existingVolume("vol-bbbbbbbbbb", "other", 1, true))...)
	s := newService(c, newDirectory())

	// Act: raising max replicas is refused; and so is attaching a volume to an app that already scales out.
	_, errScale := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa",
		&applicationv1.Application{Scaling: &applicationv1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 3}}, "scaling"))
	wide := existingApplication("app-cccccccccc", "wide")
	wide.Spec.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 3}
	require.NoError(t, c.Create(context.Background(), wide))
	_, errAttach := updateApplication(t, s, context.Background(), updateInput("app-cccccccccc",
		&applicationv1.Application{Volumes: []*applicationv1.VolumeMount{{VolumeId: "vol-bbbbbbbbbb", MountPath: "/d"}}}, "volumes"))

	// Assert
	require.ErrorIs(t, errScale, application.ErrInvalidArgument)
	require.ErrorIs(t, errAttach, application.ErrInvalidArgument)
}

func TestService_UpdateApplication_MayKeepItsOwnVolumeWhileChangingOtherThings(t *testing.T) {
	// Arrange
	app := existingApplication("app-aaaaaaaaaa", "web")
	app.Spec.Volumes = []paasv1beta1.VolumeMount{mount(testVolumeID, "/data")}
	c := newClient(t, volumeObjects(app)...)

	// Act
	_, err := updateApplication(t, newService(c, newDirectory()), context.Background(), updateInput("app-aaaaaaaaaa",
		&applicationv1.Application{Volumes: []*applicationv1.VolumeMount{{VolumeId: testVolumeID, MountPath: "/moved"}}}, "volumes"))

	// Assert
	require.NoError(t, err, "the owner is excluded from the one-holder check")
}

// --- Job ---

func jobVolumeInput(mounts ...paasv1beta1.VolumeMount) application.JobCreateInput {
	return jobInput(func(s *paasv1beta1.JobSpec) { s.Volumes = mounts })
}

func TestJobService_CreateJob_MountsAVolume(t *testing.T) {
	// Arrange
	c := newClient(t, append(baseJobObjects(), existingVolume(testVolumeID, "data", 1, true))...)

	// Act
	job, err := newJobService(c).CreateJob(context.Background(), jobVolumeInput(mount(testVolumeID, "/data")))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []paasv1beta1.VolumeMount{mount(testVolumeID, "/data")}, job.Spec.Volumes)
}

func TestJobService_CreateJob_RejectsConcurrencyAllowWithAVolume(t *testing.T) {
	// Arrange
	c := newClient(t, append(baseJobObjects(), existingVolume(testVolumeID, "data", 1, true))...)
	in := jobVolumeInput(mount(testVolumeID, "/data"))
	in.Spec.ConcurrencyPolicy = paasv1beta1.JobConcurrencyAllow

	// Act
	_, err := newJobService(c).CreateJob(context.Background(), in)

	// Assert
	require.ErrorIs(t, err, application.ErrInvalidArgument)
}

func TestJobService_CreateJob_RejectsAVolumeAnApplicationOrAnotherJobHolds(t *testing.T) {
	app := existingApplication("app-bbbbbbbbbb", "holder")
	app.Spec.Volumes = []paasv1beta1.VolumeMount{mount(testVolumeID, "/data")}
	other := existingJob("job-bbbbbbbbbb", func(s *paasv1beta1.JobSpec) {
		s.Name = "other"
		s.Volumes = []paasv1beta1.VolumeMount{mount(testVolumeID, "/data")}
	})
	for name, holder := range map[string]client.Object{"application": app, "job": other} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, append(baseJobObjects(), existingVolume(testVolumeID, "data", 1, true), holder)...)

			// Act
			_, err := newJobService(c).CreateJob(context.Background(), jobVolumeInput(mount(testVolumeID, "/data")))

			// Assert
			require.ErrorIs(t, err, application.ErrVolumeInUse)
		})
	}
}

func TestJobService_RunJob_RefusesAnOverlappingRunOfAJobWithAVolume(t *testing.T) {
	// Arrange
	job := existingJob(testJobID, func(s *paasv1beta1.JobSpec) { s.Volumes = []paasv1beta1.VolumeMount{mount(testVolumeID, "/data")} })
	running := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{
		Name: paasv1beta1.JobRunName(testJobID, "abc"), Namespace: testNS, Labels: map[string]string{paasv1beta1.LabelJobID: testJobID},
	}}
	c := newClient(t, append(baseJobObjects(), job, running)...)
	svc := newJobService(c)

	// Act
	_, err := svc.RunJob(context.Background(), testProject, testEnvID, testJobID, "")

	// Assert
	require.ErrorIs(t, err, application.ErrVolumeInUse)
}

func TestJobService_RunJob_AllowsARunWhenNoOtherRunIsGoing(t *testing.T) {
	// Arrange
	job := existingJob(testJobID, func(s *paasv1beta1.JobSpec) { s.Volumes = []paasv1beta1.VolumeMount{mount(testVolumeID, "/data")} })
	c := newClient(t, append(baseJobObjects(), job)...)

	// Act
	_, err := newJobService(c).RunJob(context.Background(), testProject, testEnvID, testJobID, "")

	// Assert
	require.NoError(t, err)
}

// --- Server: the mount permission ---

func TestServer_AttachingAVolumeNeedsTheMountPermission(t *testing.T) {
	ctx := context.Background()
	volumes := []*applicationv1.VolumeMount{{VolumeId: testVolumeID, MountPath: "/data"}}
	cases := map[string]func(*application.Server) error{
		"CreateApplication": func(s *application.Server) error {
			_, err := s.CreateApplication(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.CreateApplicationRequest{ProjectId: testProject, Volumes: volumes})))
			return err
		},
		"UpdateApplication": func(s *application.Server) error {
			_, err := s.UpdateApplication(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.UpdateApplicationRequest{
				ProjectId: testProject, Resource: &applicationv1.Application{Volumes: volumes}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"volumes"}},
			})))
			return err
		},
		"CreateJob": func(s *application.Server) error {
			_, err := s.CreateJob(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.CreateJobRequest{ProjectId: testProject, Settings: &applicationv1.JobSettings{Volumes: volumes}})))
			return err
		},
		"UpdateJob": func(s *application.Server) error {
			_, err := s.UpdateJob(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.UpdateJobRequest{
				ProjectId: testProject, Resource: &applicationv1.Job{Settings: &applicationv1.JobSettings{Volumes: volumes}}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"settings.volumes"}},
			})))
			return err
		},
	}
	for name, call := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange: may write applications and jobs, but not mount volumes.
			authz := authztest.NewAllowOnlyPermissionChecker(
				application.PermissionApplicationsCreate, application.PermissionApplicationsUpdate,
				application.PermissionJobsCreate, application.PermissionJobsUpdate)
			s := application.NewServer(&fakeApplicationOps{app: sampleApplication()}, authz, application.WithJobs(&fakeJobOps{job: sampleJob()}))

			// Act
			err := call(s)

			// Assert
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
		})
	}
}

func TestServer_CreateApplicationWithoutVolumesNeedsNoMountPermission(t *testing.T) {
	// Arrange
	authz := authztest.NewAllowOnlyPermissionChecker(application.PermissionApplicationsCreate)
	s := application.NewServer(&fakeApplicationOps{app: sampleApplication()}, authz)

	// Act
	_, err := s.CreateApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateApplicationRequest{ProjectId: testProject})))

	// Assert
	require.NoError(t, err)
}

// --- ReadWriteMany (ADR-0191) ---

const testSharedVolumeID = "vol-ssssssssss"

func sharedVolume() *paasv1beta1.Volume {
	v := existingVolume(testSharedVolumeID, "shared", 1, true)
	v.Spec.AccessMode = paasv1beta1.VolumeAccessModeReadWriteMany
	return v
}

func scaled(mounts ...paasv1beta1.VolumeMount) application.CreateInput {
	in := createInput()
	in.Volumes = mounts
	in.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 2, MaxReplicas: 2}
	return in
}

func TestService_CreateApplication_ScalesOutWhenEveryVolumeIsReadWriteMany(t *testing.T) {
	c := newClient(t, volumeObjects(sharedVolume())...)
	in := scaled(mount(testSharedVolumeID, "/repo"))

	app, err := newService(c, newDirectory()).CreateApplication(context.Background(), in)

	require.NoError(t, err)
	require.Equal(t, paasv1beta1.VolumeAccessModeReadWriteMany, app.Spec.Volumes[0].AccessMode)
	require.Empty(t, in.Volumes[0].AccessMode, "the caller's mounts are not changed")
}

func TestService_CreateApplication_StaysAtOneReplicaWithAnyReadWriteOnceVolume(t *testing.T) {
	c := newClient(t, volumeObjects(sharedVolume())...)
	in := scaled(mount(testSharedVolumeID, "/repo"), mount(testVolumeID, "/data"))

	_, err := newService(c, newDirectory()).CreateApplication(context.Background(), in)

	require.ErrorIs(t, err, application.ErrInvalidArgument)
}

// The mode is what the Volume says: a mount cannot claim it.
func TestService_CreateApplication_IgnoresAnAccessModeTheCallerClaims(t *testing.T) {
	c := newClient(t, volumeObjects()...)
	claimed := mount(testVolumeID, "/data")
	claimed.AccessMode = paasv1beta1.VolumeAccessModeReadWriteMany

	_, err := newService(c, newDirectory()).CreateApplication(context.Background(), scaled(claimed))

	require.ErrorIs(t, err, application.ErrInvalidArgument)
}

func TestService_UpdateApplication_ScalesOutAnApplicationWhoseMountHasNoModeYet(t *testing.T) {
	app := existingApplication("app-aaaaaaaaaa", "web")
	app.Spec.Volumes = []paasv1beta1.VolumeMount{mount(testSharedVolumeID, "/repo")}
	c := newClient(t, volumeObjects(app, sharedVolume())...)

	got, err := updateApplication(t, newService(c, newDirectory()), context.Background(), updateInput("app-aaaaaaaaaa",
		&applicationv1.Application{Scaling: &applicationv1.ScalingPolicy{MinReplicas: 2, MaxReplicas: 2}}, "scaling"))

	require.NoError(t, err)
	require.Equal(t, paasv1beta1.VolumeAccessModeReadWriteMany, got.Spec.Volumes[0].AccessMode)
}

func TestService_UpdateApplication_RefusesAReadWriteOnceVolumeOnAScaledOutApplication(t *testing.T) {
	app := existingApplication("app-aaaaaaaaaa", "web")
	app.Spec.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 2, MaxReplicas: 2}
	app.Spec.Volumes = []paasv1beta1.VolumeMount{mount(testSharedVolumeID, "/repo")}
	app.Spec.Volumes[0].AccessMode = paasv1beta1.VolumeAccessModeReadWriteMany
	c := newClient(t, volumeObjects(app, sharedVolume())...)

	_, err := updateApplication(t, newService(c, newDirectory()), context.Background(), updateInput("app-aaaaaaaaaa",
		&applicationv1.Application{Volumes: []*applicationv1.VolumeMount{{VolumeId: testVolumeID, MountPath: "/data"}}}, "volumes"))

	require.ErrorIs(t, err, application.ErrInvalidArgument)
}
