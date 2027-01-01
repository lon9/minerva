package application_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/application"
	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

const volumeID = "9a3c1d70-2e54-4b8f-a6d1-7c0e5b2f4a18"

type fakeVolumeServer struct {
	applicationv1.UnimplementedVolumeServiceServer
	volumes []*applicationv1.Volume

	created *applicationv1.CreateVolumeRequest
	updated *applicationv1.UpdateVolumeRequest
	deleted *applicationv1.DeleteVolumeRequest
}

func (f *fakeVolumeServer) CreateVolume(_ context.Context, r *applicationv1.CreateVolumeRequest) (*applicationv1.Volume, error) {
	f.created = r
	return &applicationv1.Volume{VolumeId: volumeID, Name: r.Name, SizeGb: r.SizeGb, DeletionProtection: true}, nil
}

func (f *fakeVolumeServer) GetVolume(_ context.Context, r *applicationv1.GetVolumeRequest) (*applicationv1.Volume, error) {
	return &applicationv1.Volume{VolumeId: r.VolumeId, Name: "data", SizeGb: 5, Etag: "etag-1"}, nil
}

func (f *fakeVolumeServer) ListVolumes(context.Context, *applicationv1.ListVolumesRequest) (*applicationv1.ListVolumesResponse, error) {
	return &applicationv1.ListVolumesResponse{Volumes: f.volumes}, nil
}

func (f *fakeVolumeServer) UpdateVolume(_ context.Context, r *applicationv1.UpdateVolumeRequest) (*applicationv1.Volume, error) {
	f.updated = r
	return &applicationv1.Volume{VolumeId: r.VolumeId, Name: "data", SizeGb: r.Resource.GetSizeGb()}, nil
}

func (f *fakeVolumeServer) DeleteVolume(_ context.Context, r *applicationv1.DeleteVolumeRequest) (*applicationv1.DeleteVolumeResponse, error) {
	f.deleted = r
	return &applicationv1.DeleteVolumeResponse{}, nil
}

// fakeAppServer records CreateApplication / UpdateApplication so --volume can be asserted.
type fakeAppServer struct {
	applicationv1.UnimplementedApplicationServiceServer
	created *applicationv1.CreateApplicationRequest
	updated *applicationv1.UpdateApplicationRequest
}

func (f *fakeAppServer) CreateApplication(_ context.Context, r *applicationv1.CreateApplicationRequest) (*applicationv1.Application, error) {
	f.created = r
	return &applicationv1.Application{ApplicationId: appID, Name: r.Name, DisplayName: r.DisplayName}, nil
}

func (f *fakeAppServer) GetApplication(context.Context, *applicationv1.GetApplicationRequest) (*applicationv1.Application, error) {
	return &applicationv1.Application{ApplicationId: appID, Etag: "e1"}, nil
}

func (f *fakeAppServer) UpdateApplication(_ context.Context, r *applicationv1.UpdateApplicationRequest) (*applicationv1.Application, error) {
	f.updated = r
	return &applicationv1.Application{ApplicationId: appID, DisplayName: "web"}, nil
}

func newVolumeFactory(t *testing.T, apps applicationv1.ApplicationServiceServer, vols applicationv1.VolumeServiceServer, jobs applicationv1.JobServiceServer) (*cmdutil.Factory, *bytes.Buffer) {
	t.Helper()
	return clitest.NewFactory(t, func(s *grpc.Server) {
		applicationv1.RegisterApplicationServiceServer(s, apps)
		applicationv1.RegisterVolumeServiceServer(s, vols)
		applicationv1.RegisterJobServiceServer(s, jobs)
	})
}

func execVolume(t *testing.T, f *cmdutil.Factory, out *bytes.Buffer, args ...string) error {
	t.Helper()
	root := clitest.NewRootCmd(application.NewCommand(f), application.NewJobsCommand(f), application.NewVolumesCommand(f))
	return clitest.Exec(t, root, out, args...)
}

func TestVolumeCreate_SendsSizeAndLeavesProtectionUnset(t *testing.T) {
	vols := &fakeVolumeServer{}
	f, out := newVolumeFactory(t, &fakeAppServer{}, vols, applicationv1.UnimplementedJobServiceServer{})

	err := execVolume(t, f, out, append([]string{"volumes", "create", "--name", "data", "--size-gb", "5"}, scopeArgs()...)...)

	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if vols.created.GetName() != "data" || vols.created.GetSizeGb() != 5 {
		t.Fatalf("request = %v", vols.created)
	}
	if vols.created.DeletionProtection != nil {
		t.Errorf("deletion_protection must stay unset unless --deletion-protection is given")
	}
	if !strings.Contains(out.String(), volumeID) {
		t.Errorf("output lacks the id: %q", out.String())
	}
}

func TestVolumeCreate_RequiresSize(t *testing.T) {
	f, out := newVolumeFactory(t, &fakeAppServer{}, &fakeVolumeServer{}, applicationv1.UnimplementedJobServiceServer{})

	err := execVolume(t, f, out, append([]string{"volumes", "create", "--name", "data"}, scopeArgs()...)...)

	if err == nil {
		t.Fatal("want an error for a missing --size-gb")
	}
}

func TestVolumeList_PrintsRows(t *testing.T) {
	vols := &fakeVolumeServer{volumes: []*applicationv1.Volume{{VolumeId: volumeID, Name: "data", SizeGb: 5}}}
	f, out := newVolumeFactory(t, &fakeAppServer{}, vols, applicationv1.UnimplementedJobServiceServer{})

	err := execVolume(t, f, out, append([]string{"volumes", "list"}, scopeArgs()...)...)

	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	for _, want := range []string{"NAME", "SIZE_GB", "data"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q: %q", want, out.String())
		}
	}
}

func TestVolumeUpdate_GrowsSizeWithEtag(t *testing.T) {
	vols := &fakeVolumeServer{volumes: []*applicationv1.Volume{{VolumeId: volumeID, Name: "data"}}}
	f, out := newVolumeFactory(t, &fakeAppServer{}, vols, applicationv1.UnimplementedJobServiceServer{})

	err := execVolume(t, f, out, append([]string{"volumes", "update", "data", "--size-gb", "8"}, scopeArgs()...)...)

	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	u := vols.updated
	if u.VolumeId != volumeID || u.Resource.GetSizeGb() != 8 || u.Resource.GetEtag() != "etag-1" {
		t.Fatalf("request = %v", u)
	}
	if got := strings.Join(u.UpdateMask.GetPaths(), ","); got != "size_gb" {
		t.Errorf("mask = %q", got)
	}
}

func TestVolumeUpdate_NothingGiven(t *testing.T) {
	f, out := newVolumeFactory(t, &fakeAppServer{}, &fakeVolumeServer{}, applicationv1.UnimplementedJobServiceServer{})

	err := execVolume(t, f, out, append([]string{"volumes", "update", volumeID}, scopeArgs()...)...)

	if err == nil {
		t.Fatal("want an error when no setting flag is given")
	}
}

func TestVolumeDelete_WithoutYesDoesNotDelete(t *testing.T) {
	vols := &fakeVolumeServer{}
	f, out := newVolumeFactory(t, &fakeAppServer{}, vols, applicationv1.UnimplementedJobServiceServer{})

	_ = execVolume(t, f, out, append([]string{"volumes", "delete", volumeID}, scopeArgs()...)...)

	if vols.deleted != nil {
		t.Fatalf("deleted without confirmation: %v", vols.deleted)
	}
}

func TestVolumeDelete_YesDeletes(t *testing.T) {
	vols := &fakeVolumeServer{}
	f, out := newVolumeFactory(t, &fakeAppServer{}, vols, applicationv1.UnimplementedJobServiceServer{})

	err := execVolume(t, f, out, append([]string{"volumes", "delete", volumeID, "--yes"}, scopeArgs()...)...)

	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if vols.deleted.GetVolumeId() != volumeID {
		t.Fatalf("request = %v", vols.deleted)
	}
}

func TestApplicationCreate_VolumeFlagResolvesNameToID(t *testing.T) {
	apps := &fakeAppServer{}
	vols := &fakeVolumeServer{volumes: []*applicationv1.Volume{{VolumeId: volumeID, Name: "data"}}}
	f, out := newVolumeFactory(t, apps, vols, applicationv1.UnimplementedJobServiceServer{})

	err := execVolume(t, f, out, append([]string{"applications", "create", "--name", "web", "--volume", "data:/var/lib/data"}, scopeArgs()...)...)

	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	got := apps.created.GetVolumes()
	if len(got) != 1 || got[0].VolumeId != volumeID || got[0].MountPath != "/var/lib/data" {
		t.Fatalf("volumes = %v", got)
	}
}

func TestApplicationCreate_VolumeFlagRejectsMalformed(t *testing.T) {
	for _, v := range []string{"data", "data:", ":/x", "data:relative"} {
		f, out := newVolumeFactory(t, &fakeAppServer{}, &fakeVolumeServer{}, applicationv1.UnimplementedJobServiceServer{})

		err := execVolume(t, f, out, append([]string{"applications", "create", "--name", "web", "--volume", v}, scopeArgs()...)...)

		if err == nil {
			t.Errorf("--volume %q: want an error", v)
		}
	}
}

func TestApplicationUpdate_VolumeFlagReplacesVolumes(t *testing.T) {
	apps := &fakeAppServer{}
	f, out := newVolumeFactory(t, apps, &fakeVolumeServer{}, applicationv1.UnimplementedJobServiceServer{})

	err := execVolume(t, f, out, append([]string{"applications", "update", appID, "--volume", volumeID + ":/data"}, scopeArgs()...)...)

	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if got := strings.Join(apps.updated.UpdateMask.GetPaths(), ","); got != "volumes" {
		t.Errorf("mask = %q", got)
	}
	if v := apps.updated.Resource.GetVolumes(); len(v) != 1 || v[0].VolumeId != volumeID {
		t.Errorf("volumes = %v", v)
	}
}

func TestJobCreate_VolumeFlagSetsMounts(t *testing.T) {
	jobs := &fakeJobServer{}
	f, out := newVolumeFactory(t, &fakeAppServer{}, &fakeVolumeServer{}, jobs)

	err := execVolume(t, f, out, append([]string{"jobs", "create", "--name", "j", "--build", "b-1", "--volume", volumeID + ":/data"}, scopeArgs()...)...)

	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if v := jobs.created.GetSettings().GetVolumes(); len(v) != 1 || v[0].MountPath != "/data" {
		t.Errorf("volumes = %v", v)
	}
}

func TestVolumeCreate_AccessModeRWX(t *testing.T) {
	vols := &fakeVolumeServer{}
	f, out := newVolumeFactory(t, &fakeAppServer{}, vols, applicationv1.UnimplementedJobServiceServer{})

	err := execVolume(t, f, out, append([]string{"volumes", "create", "--name", "data", "--size-gb", "5", "--access-mode", "rwx"}, scopeArgs()...)...)

	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if vols.created.GetAccessMode() != applicationv1.VolumeAccessMode_VOLUME_ACCESS_MODE_READ_WRITE_MANY {
		t.Errorf("access_mode = %v", vols.created.GetAccessMode())
	}
}

func TestVolumeCreate_RejectsUnknownAccessMode(t *testing.T) {
	f, out := newVolumeFactory(t, &fakeAppServer{}, &fakeVolumeServer{}, applicationv1.UnimplementedJobServiceServer{})

	err := execVolume(t, f, out, append([]string{"volumes", "create", "--name", "data", "--size-gb", "5", "--access-mode", "nfs"}, scopeArgs()...)...)

	if err == nil || !strings.Contains(err.Error(), "--access-mode") {
		t.Fatalf("want an --access-mode error, got %v", err)
	}
}

func TestVolumeCreate_TaskFlagSetsTaskID(t *testing.T) {
	// Arrange
	vols := &fakeVolumeServer{}
	f, out := newVolumeFactory(t, &fakeAppServer{}, vols, applicationv1.UnimplementedJobServiceServer{})
	const taskID = "6f1b0f0e-2f55-4c0e-9d5e-5b1f3d0c9a11"

	// Act
	err := execVolume(t, f, out, append([]string{"volumes", "create", "--name", "data", "--size-gb", "1", "--task", taskID}, scopeArgs()...)...)

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if vols.created.GetTaskId() != taskID {
		t.Errorf("task_id = %q, want %q", vols.created.GetTaskId(), taskID)
	}
}
