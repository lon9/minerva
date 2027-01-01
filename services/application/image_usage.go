package application

import (
	"context"
	"fmt"
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
)

// MaxImageUsersReturned caps the Releases FindWorkloadsUsingImage names; the
// total is still exact, so the caller can say "and N more".
const MaxImageUsersReturned = 10

// Kinds of workload that can use an image.
const (
	ImageUserRelease         = "Release"
	ImageUserFunctionVersion = "FunctionVersion"
	ImageUserJob             = "Job"
)

// ImageUser is one live workload version, or one Job, using an image.
type ImageUser struct {
	ClusterID     string
	EnvironmentID string
	// Kind is ImageUserRelease, ImageUserFunctionVersion or ImageUserJob.
	Kind string
	// WorkloadID is the Application, Function or Job id.
	WorkloadID string
	// VersionID is the Release or FunctionVersion name, empty for a Job, which has no versions.
	VersionID string
	Phase     string
}

// ImageUsage is the result of ImageUsageFinder.Find.
type ImageUsage struct {
	// Users are the first MaxImageUsersReturned matches.
	Users []ImageUser
	// Total is the number of matches.
	Total int
}

// ImageUsageFinder answers whether a live workload uses an image in the
// Project's registry namespace, so Registry can refuse to delete one that is in
// use. A Release is live when Pending, RollingOut or Active, a FunctionVersion
// when Pending or Ready (either also while its phase is not written yet). A
// Superseded one is a rollback candidate, not a user, so it does not protect the
// image. An external image (Build source type image) is not in this registry, so
// it is never reported.
type ImageUsageFinder struct {
	client   client.Client
	clusters func() []string
}

// ImageUsageOption configures an ImageUsageFinder.
type ImageUsageOption func(*ImageUsageFinder)

// WithImageClusters makes the finder visit each of these workload clusters
// (ADR-0097); the client must then be a kubeclient.Routed. Without it the
// client's single default cluster is searched.
func WithImageClusters(ids func() []string) ImageUsageOption {
	return func(f *ImageUsageFinder) { f.clusters = ids }
}

// NewImageUsageFinder returns a finder over c.
func NewImageUsageFinder(c client.Client, opts ...ImageUsageOption) *ImageUsageFinder {
	f := &ImageUsageFinder{client: c}
	for _, opt := range opts {
		opt(f)
	}
	return f
}

// Find returns the live Releases of projectID whose Build pushed repository,
// at digest when digest is not empty. A cluster that cannot be listed fails the
// whole call: an answer that skipped it could report "unused" for an image that
// is running there.
func (f *ImageUsageFinder) Find(ctx context.Context, projectID, repository, digest string) (ImageUsage, error) {
	var usage ImageUsage
	visit := func(ctx context.Context, clusterID string) error {
		users, err := f.findInCluster(ctx, clusterID, projectID, repository, digest)
		if err != nil {
			return err
		}
		for _, u := range users {
			usage.Total++
			if len(usage.Users) < MaxImageUsersReturned {
				usage.Users = append(usage.Users, u)
			}
		}
		return nil
	}
	var clusters []string
	if f.clusters != nil {
		clusters = f.clusters()
	}
	if len(clusters) == 0 {
		return usage, visit(ctx, "")
	}
	for _, id := range clusters {
		if err := visit(kubeclient.WithCluster(ctx, id), id); err != nil {
			return ImageUsage{}, fmt.Errorf("cluster %s: %w", id, err)
		}
	}
	return usage, nil
}

type buildKey struct{ namespace, name string }

func (f *ImageUsageFinder) findInCluster(ctx context.Context, clusterID, projectID, repository, digest string) ([]ImageUser, error) {
	byProject := client.MatchingLabels{paasv1beta1.LabelProjectID: projectID}

	// Builds first, reduced to the ones whose image is this repository's (and digest): a workload
	// version only needs its Build's image. The "/<project>/<repository>@" shape is how the Build
	// reconciler accepts a pushed image, so it excludes external images that merely share the name.
	pushed := "/" + projectID + "/" + repository + "@"
	matching := map[buildKey]bool{}
	var builds paasv1beta1.BuildList
	if err := kubeclient.EachPage(ctx, f.client, &builds, kubeclient.DefaultPageSize, func() error {
		for i := range builds.Items {
			b := &builds.Items[i]
			if !strings.Contains(b.Status.ImageRef, pushed) {
				continue
			}
			if digest != "" && !strings.HasSuffix(b.Status.ImageRef, "@"+digest) {
				continue
			}
			matching[buildKey{b.Namespace, b.Name}] = true
		}
		return nil
	}, byProject); err != nil {
		return nil, fmt.Errorf("application: list builds: %w", err)
	}
	if len(matching) == 0 {
		return nil, nil
	}

	var users []ImageUser
	var releases paasv1beta1.ReleaseList
	if err := kubeclient.EachPage(ctx, f.client, &releases, kubeclient.DefaultPageSize, func() error {
		for i := range releases.Items {
			r := &releases.Items[i]
			if !isLiveRelease(r.Status.Phase) || !matching[buildKey{r.Namespace, r.Spec.BuildRef}] {
				continue
			}
			users = append(users, ImageUser{
				ClusterID: clusterID, EnvironmentID: r.Labels[paasv1beta1.LabelEnvironmentID], Kind: ImageUserRelease,
				WorkloadID: r.Labels[paasv1beta1.LabelApplicationID], VersionID: r.Name, Phase: string(r.Status.Phase),
			})
		}
		return nil
	}, byProject); err != nil {
		return nil, fmt.Errorf("application: list releases: %w", err)
	}

	var versions paasv1beta1.FunctionVersionList
	if err := kubeclient.EachPage(ctx, f.client, &versions, kubeclient.DefaultPageSize, func() error {
		for i := range versions.Items {
			v := &versions.Items[i]
			if !isLiveFunctionVersion(v.Status.Phase) || !matching[buildKey{v.Namespace, v.Spec.BuildRef}] {
				continue
			}
			users = append(users, ImageUser{
				ClusterID: clusterID, EnvironmentID: v.Labels[paasv1beta1.LabelEnvironmentID], Kind: ImageUserFunctionVersion,
				WorkloadID: v.Labels[paasv1beta1.LabelFunctionID], VersionID: v.Name, Phase: string(v.Status.Phase),
			})
		}
		return nil
	}, byProject); err != nil {
		return nil, fmt.Errorf("application: list function versions: %w", err)
	}

	// A Job pulls its image at every run, however long ago the last one was.
	var jobs paasv1beta1.JobList
	if err := kubeclient.EachPage(ctx, f.client, &jobs, kubeclient.DefaultPageSize, func() error {
		for i := range jobs.Items {
			j := &jobs.Items[i]
			if !matching[buildKey{j.Namespace, j.Spec.BuildRef}] {
				continue
			}
			users = append(users, ImageUser{
				ClusterID: clusterID, EnvironmentID: j.Labels[paasv1beta1.LabelEnvironmentID], Kind: ImageUserJob, WorkloadID: j.Name,
			})
		}
		return nil
	}, byProject); err != nil {
		return nil, fmt.Errorf("application: list jobs: %w", err)
	}
	return users, nil
}

// isLiveRelease reports whether a Release with this phase is running or about to.
func isLiveRelease(phase paasv1beta1.ReleasePhase) bool {
	switch phase {
	case "", paasv1beta1.ReleasePhasePending, paasv1beta1.ReleasePhaseRollingOut, paasv1beta1.ReleasePhaseActive:
		return true
	default:
		return false
	}
}

// isLiveFunctionVersion reports whether a FunctionVersion with this phase is serving or about to.
func isLiveFunctionVersion(phase paasv1beta1.FunctionVersionPhase) bool {
	switch phase {
	case "", paasv1beta1.FunctionVersionPending, paasv1beta1.FunctionVersionReady:
		return true
	default:
		return false
	}
}
