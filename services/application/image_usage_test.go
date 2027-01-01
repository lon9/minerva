package application_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/services/application"
)

const (
	usageDigest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	otherDigest = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// usageBuild is a succeeded Build that pushed repository at digest.
func usageBuild(name, projectID, repository, digest string) *paasv1beta1.Build {
	b := &paasv1beta1.Build{ObjectMeta: labelled(name, "env-e1", projectID, "e1")}
	b.Spec.Destination.Repository = repository
	b.Status.ImageRef = fmt.Sprintf("registry.example/%s/%s@%s", projectID, repository, digest)
	return b
}

func usageRelease(name, projectID, buildRef string, phase paasv1beta1.ReleasePhase) *paasv1beta1.Release {
	r := &paasv1beta1.Release{ObjectMeta: labelled(name, "env-e1", projectID, "e1")}
	r.Labels[paasv1beta1.LabelApplicationID] = "app-1"
	r.Spec.BuildRef = buildRef
	r.Status.Phase = phase
	return r
}

func TestImageUsageFinder_ReportsOnlyLiveReleasesOfTheProjectUsingThatImage(t *testing.T) {
	// Arrange
	kube := newClient(t,
		usageBuild("b-web", "p1", "web", usageDigest),
		usageBuild("b-old", "p1", "web", otherDigest),
		usageBuild("b-api", "p1", "api", usageDigest),
		usageBuild("b-other-project", "p2", "web", usageDigest),
		usageRelease("r-active", "p1", "b-web", paasv1beta1.ReleasePhaseActive),
		usageRelease("r-rolling", "p1", "b-web", paasv1beta1.ReleasePhaseRollingOut),
		usageRelease("r-pending", "p1", "b-web", paasv1beta1.ReleasePhasePending),
		usageRelease("r-new", "p1", "b-web", ""),
		usageRelease("r-superseded", "p1", "b-web", paasv1beta1.ReleasePhaseSuperseded),
		usageRelease("r-failed", "p1", "b-web", paasv1beta1.ReleasePhaseFailed),
		usageRelease("r-old-image", "p1", "b-old", paasv1beta1.ReleasePhaseActive),
		usageRelease("r-other-repo", "p1", "b-api", paasv1beta1.ReleasePhaseActive),
		usageRelease("r-other-project", "p2", "b-other-project", paasv1beta1.ReleasePhaseActive),
	)
	finder := application.NewImageUsageFinder(kube)

	// Act
	got, err := finder.Find(context.Background(), "p1", "web", usageDigest)

	// Assert
	require.NoError(t, err)
	var names []string
	for _, u := range got.Users {
		names = append(names, u.VersionID)
	}
	require.ElementsMatch(t, []string{"r-active", "r-rolling", "r-pending", "r-new"}, names)
	require.Equal(t, 4, got.Total)
	require.Equal(t, "e1", got.Users[0].EnvironmentID)
	require.Equal(t, "Release", got.Users[0].Kind)
	require.Equal(t, "app-1", got.Users[0].WorkloadID)
}

// A Build from an existing external image (source.type=image) still carries a destination
// repository, but its image lives outside the Project's registry namespace: deleting a tag of that
// repository name in zot cannot affect it, so it must not block the delete.
func TestImageUsageFinder_IgnoresReleasesOfExternalImagesThatShareARepositoryName(t *testing.T) {
	external := usageBuild("b-external", "p1", "web", usageDigest)
	external.Status.ImageRef = "docker.io/library/nginx@" + usageDigest
	kube := newClient(t, external, usageRelease("r-external", "p1", "b-external", paasv1beta1.ReleasePhaseActive))

	got, err := application.NewImageUsageFinder(kube).Find(context.Background(), "p1", "web", "")

	require.NoError(t, err)
	require.Zero(t, got.Total)
}

func usageFunctionVersion(name, projectID, buildRef string, phase paasv1beta1.FunctionVersionPhase) *paasv1beta1.FunctionVersion {
	v := &paasv1beta1.FunctionVersion{ObjectMeta: labelled(name, "env-e1", projectID, "e1")}
	v.Labels[paasv1beta1.LabelFunctionID] = "fn-1"
	v.Spec.BuildRef = buildRef
	v.Status.Phase = phase
	return v
}

func TestImageUsageFinder_CountsLiveFunctionVersionsAndNotSupersededOnes(t *testing.T) {
	kube := newClient(t,
		usageBuild("b-fn", "p1", "fn-1", usageDigest),
		usageFunctionVersion("fnv-ready", "p1", "b-fn", paasv1beta1.FunctionVersionReady),
		usageFunctionVersion("fnv-pending", "p1", "b-fn", paasv1beta1.FunctionVersionPending),
		usageFunctionVersion("fnv-new", "p1", "b-fn", ""),
		usageFunctionVersion("fnv-superseded", "p1", "b-fn", paasv1beta1.FunctionVersionSuperseded),
		usageFunctionVersion("fnv-failed", "p1", "b-fn", paasv1beta1.FunctionVersionFailed),
	)

	got, err := application.NewImageUsageFinder(kube).Find(context.Background(), "p1", "fn-1", usageDigest)

	require.NoError(t, err)
	require.Equal(t, 3, got.Total)
	for _, u := range got.Users {
		require.Equal(t, "FunctionVersion", u.Kind)
		require.Equal(t, "fn-1", u.WorkloadID)
	}
}

func TestImageUsageFinder_WithoutADigestMatchesAnyImageOfTheRepository(t *testing.T) {
	kube := newClient(t,
		usageBuild("b-1", "p1", "web", usageDigest),
		usageBuild("b-2", "p1", "web", otherDigest),
		usageRelease("r-1", "p1", "b-1", paasv1beta1.ReleasePhaseActive),
		usageRelease("r-2", "p1", "b-2", paasv1beta1.ReleasePhaseActive),
	)

	got, err := application.NewImageUsageFinder(kube).Find(context.Background(), "p1", "web", "")

	require.NoError(t, err)
	require.Equal(t, 2, got.Total)
}

func TestImageUsageFinder_ReturnsTheFirstFewUsersAndTheTotal(t *testing.T) {
	objs := []client.Object{usageBuild("b-web", "p1", "web", usageDigest)}
	for i := range 15 {
		objs = append(objs, usageRelease(fmt.Sprintf("r-%02d", i), "p1", "b-web", paasv1beta1.ReleasePhaseActive))
	}

	got, err := application.NewImageUsageFinder(newClient(t, objs...)).Find(context.Background(), "p1", "web", "")

	require.NoError(t, err)
	require.Equal(t, 15, got.Total)
	require.Len(t, got.Users, application.MaxImageUsersReturned)
}

func TestImageUsageFinder_SearchesEveryWorkloadCluster(t *testing.T) {
	clusters := fakeClusters{
		"a": newClient(t),
		"b": newClient(t, usageBuild("b-web", "p1", "web", usageDigest), usageRelease("r-b", "p1", "b-web", paasv1beta1.ReleasePhaseActive)),
	}

	got, err := application.NewImageUsageFinder(kubeclient.NewRouted(clusters), application.WithImageClusters(kubeclient.StaticClusters("a", "b"))).
		Find(context.Background(), "p1", "web", usageDigest)

	require.NoError(t, err)
	require.Equal(t, 1, got.Total)
	require.Equal(t, "b", got.Users[0].ClusterID)
}

func TestImageUsageFinder_FailsWhenAClusterCannotBeListedSoAUseIsNeverMissed(t *testing.T) {
	// Arrange: cluster b is not served; an empty answer would read as "unused".
	clusters := fakeClusters{"a": newClient(t)}
	finder := application.NewImageUsageFinder(kubeclient.NewRouted(clusters), application.WithImageClusters(kubeclient.StaticClusters("a", "b")))

	_, err := finder.Find(context.Background(), "p1", "web", usageDigest)

	require.Error(t, err)
}

// A Job runs its Build's image on a schedule or on demand, so deleting the image would break its next run.
func TestImageUsageFinder_CountsJobsThatUseTheImage(t *testing.T) {
	// Arrange
	job := &paasv1beta1.Job{ObjectMeta: labelled("job-1", "env-e1", "p1", "e1")}
	job.Spec.BuildRef = "b-web"
	other := &paasv1beta1.Job{ObjectMeta: labelled("job-2", "env-e1", "p1", "e1")}
	other.Spec.BuildRef = "b-api"
	kube := newClient(t, usageBuild("b-web", "p1", "web", usageDigest), usageBuild("b-api", "p1", "api", usageDigest), job, other)

	// Act
	got, err := application.NewImageUsageFinder(kube).Find(context.Background(), "p1", "web", usageDigest)

	// Assert
	require.NoError(t, err)
	require.Equal(t, 1, got.Total)
	require.Equal(t, []application.ImageUser{{EnvironmentID: "e1", Kind: "Job", WorkloadID: "job-1"}}, got.Users)
}
