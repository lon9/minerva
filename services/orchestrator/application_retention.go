package orchestrator

import (
	"context"
	"sort"

	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// DefaultReleaseRetentionCount is ADR-0083's starting-point RELEASE_RETENTION_COUNT.
const DefaultReleaseRetentionCount = 10

func (c Config) releaseRetention() int {
	if c.ReleaseRetentionCount > 0 {
		return c.ReleaseRetentionCount
	}
	return DefaultReleaseRetentionCount
}

// pruneReleases deletes the Application's Superseded and Failed Releases that
// are older than its newest `retention` ones. The active Release, the one the
// workload currently runs (the Rollback target while a rollout is in flight)
// and anything not yet finished are never deleted (ADR-0083 1.). Releases are
// immutable, so deleting one cannot affect the others.
// ReleaseApplicationIndex is the cache field index over a Release's spec.applicationRef.
const ReleaseApplicationIndex = "paas.dev/release-application-ref"

func releaseApplicationIndexer(obj client.Object) []string {
	rel, ok := obj.(*paasv1beta1.Release)
	if !ok || rel.Spec.ApplicationRef == "" {
		return nil
	}
	return []string{rel.Spec.ApplicationRef}
}

// releasesOf lists the Releases of app. With the field index registered
// (SetupWithManager) this is a lookup; without it (a client that is not
// cache-backed) it is the scan over every Release of the Namespace.
func (r *ApplicationReconciler) releasesOf(ctx context.Context, app *paasv1beta1.Application) ([]paasv1beta1.Release, error) {
	var list paasv1beta1.ReleaseList
	if r.ReleasesIndexed {
		if err := r.List(ctx, &list, client.InNamespace(app.Namespace), client.MatchingFields{ReleaseApplicationIndex: app.Name}); err != nil {
			return nil, err
		}
		return list.Items, nil
	}
	if err := r.List(ctx, &list, client.InNamespace(app.Namespace)); err != nil {
		return nil, err
	}
	own := list.Items[:0]
	for _, rel := range list.Items {
		if rel.Spec.ApplicationRef == app.Name {
			own = append(own, rel)
		}
	}
	return own, nil
}

func (r *ApplicationReconciler) pruneReleases(ctx context.Context, app *paasv1beta1.Application) error {
	releases, err := r.releasesOf(ctx, app)
	if err != nil {
		return err
	}
	for _, rel := range releasesToPrune(releases, app, r.Config.releaseRetention()) {
		if err := client.IgnoreNotFound(r.Delete(ctx, rel)); err != nil {
			return err
		}
	}
	return nil
}

func releasesToPrune(all []paasv1beta1.Release, app *paasv1beta1.Application, retention int) []*paasv1beta1.Release {
	own := make([]*paasv1beta1.Release, 0, len(all))
	for i := range all {
		if all[i].Spec.ApplicationRef == app.Name {
			own = append(own, &all[i])
		}
	}
	sort.Slice(own, func(i, j int) bool {
		if !own[i].CreationTimestamp.Equal(&own[j].CreationTimestamp) {
			return own[i].CreationTimestamp.After(own[j].CreationTimestamp.Time)
		}
		return own[i].Name > own[j].Name
	})
	var doomed []*paasv1beta1.Release
	for i, rel := range own {
		if i < retention || rel.Name == app.Spec.ActiveReleaseRef || rel.Name == app.Status.CurrentReleaseRef {
			continue
		}
		if rel.Status.Phase == paasv1beta1.ReleasePhaseSuperseded || rel.Status.Phase == paasv1beta1.ReleasePhaseFailed {
			doomed = append(doomed, rel)
		}
	}
	return doomed
}
