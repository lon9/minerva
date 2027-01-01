package manifest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

// An Application or Job names its Volume in volumeId; apply turns the name
// into an id, so one manifest works in every Environment.
const volumeRefsManifest = `
apiVersion: minerva.dev/v1
kind: Application
metadata: {name: web, project: shop, environment: prod}
spec:
  volumes:
    - {volumeId: data, mountPath: /data}
---
apiVersion: minerva.dev/v1
kind: Job
metadata: {name: nightly, project: shop, environment: prod}
spec:
  settings:
    volumes:
      - {volumeId: data, mountPath: /data}
---
apiVersion: minerva.dev/v1
kind: Volume
metadata: {name: data, project: shop, environment: prod}
spec: {sizeGb: 5}
`

func volumeRefsResolved(t *testing.T) []Resolved {
	t.Helper()
	ordered, err := Order(mustParseInternal(t, volumeRefsManifest))
	require.NoError(t, err)
	out := make([]Resolved, len(ordered))
	for i, r := range ordered {
		out[i] = Resolved{Resource: r, ProjectID: "p1", EnvironmentID: "e1"}
	}
	return out
}

func entryOf(t *testing.T, p Plan, kind Kind) Entry {
	t.Helper()
	for _, e := range p.Entries {
		if e.Resolved.Kind == kind {
			return e
		}
	}
	t.Fatalf("no %s in the plan", kind)
	return Entry{}
}

func TestOrder_PutsTheVolumeBeforeTheApplicationAndJobThatMountIt(t *testing.T) {
	// Act
	ordered, err := Order(mustParseInternal(t, volumeRefsManifest))

	// Assert
	require.NoError(t, err)
	assert.Equal(t, KindVolume, ordered[0].Kind)
}

func TestBuildPlan_VolumeNamesBecomeIdsOfAnExistingVolume(t *testing.T) {
	// Arrange
	f := &fakeFinder{live: map[string]proto.Message{
		"Volume/data": &applicationv1.Volume{VolumeId: "vol-1", Name: "data", SizeGb: 5},
	}}

	// Act
	plan, err := BuildPlan(context.Background(), f, volumeRefsResolved(t), Marking{})

	// Assert
	require.NoError(t, err)
	app := entryOf(t, plan, KindApplication).Resolved.Spec.(*applicationv1.CreateApplicationRequest)
	assert.Equal(t, "vol-1", app.Volumes[0].VolumeId)
	job := entryOf(t, plan, KindJob).Resolved.Spec.(*applicationv1.CreateJobRequest)
	assert.Equal(t, "vol-1", job.Settings.Volumes[0].VolumeId)
}

func TestBuildPlan_VolumeStillToBeCreatedIsNotAnError(t *testing.T) {
	// Act
	plan, err := BuildPlan(context.Background(), &fakeFinder{}, volumeRefsResolved(t), Marking{})

	// Assert
	require.NoError(t, err)
	assert.Equal(t, ActionCreate, entryOf(t, plan, KindApplication).Change.Action)
}

func TestBuildPlan_MountOfAnUnknownVolumeNamesItAndExplainsNamesAreRequired(t *testing.T) {
	// Arrange: the Volume is neither declared nor existing
	ordered, err := Order(mustParseInternal(t, volumeRefsManifest)[:1])
	require.NoError(t, err)
	rs := []Resolved{{Resource: ordered[0], ProjectID: "p1", EnvironmentID: "e1"}}

	// Act
	_, err = BuildPlan(context.Background(), &fakeFinder{}, rs, Marking{})

	// Assert
	require.Error(t, err)
	assert.Contains(t, err.Error(), `Volume "data"`)
	assert.Contains(t, err.Error(), "name")
}

func TestExportProject_VolumeMountsUseNamesAndApplyBack(t *testing.T) {
	// Arrange
	r := shopReader()
	r.apps["e1"][0].Volumes = []*applicationv1.VolumeMount{{VolumeId: "v1", MountPath: "/data"}}
	r.jobs = map[string][]*applicationv1.Job{"e1": {{JobId: "j1", Name: "nightly", Settings: &applicationv1.JobSettings{
		Volumes: []*applicationv1.VolumeMount{{VolumeId: "v1", MountPath: "/data"}}}}}}

	// Act
	doc, warnings, err := ExportProject(context.Background(), r, "shop", "prod")

	// Assert
	require.NoError(t, err)
	assert.Empty(t, warnings)
	var sawApp, sawJob bool
	for _, res := range parseAll(t, doc) {
		switch spec := res.Spec.(type) {
		case *applicationv1.CreateApplicationRequest:
			sawApp = true
			assert.Equal(t, "data", spec.Volumes[0].VolumeId)
		case *applicationv1.CreateJobRequest:
			sawJob = true
			assert.Equal(t, "data", spec.Settings.Volumes[0].VolumeId)
		}
	}
	assert.True(t, sawApp && sawJob, "Application and Job are exported:\n%s", doc)
}

func TestApply_CreatesTheVolumeThenTheMountsWithItsNewId(t *testing.T) {
	// Arrange
	c := newCluster(nil)

	// Act
	_, err := Apply(context.Background(), c, c, volumeRefsResolved(t), fastOpts)

	// Assert
	require.NoError(t, err)
	require.Len(t, c.requests, 3)
	assert.IsType(t, &applicationv1.CreateVolumeRequest{}, c.requests[0])
	for _, req := range c.requests[1:] {
		switch r := req.(type) {
		case *applicationv1.CreateApplicationRequest:
			assert.Equal(t, "vol-new", r.Volumes[0].VolumeId)
		case *applicationv1.CreateJobRequest:
			assert.Equal(t, "vol-new", r.Settings.Volumes[0].VolumeId)
		}
	}
}
