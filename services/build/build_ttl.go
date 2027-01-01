package build

import (
	"context"
	"fmt"
	"sync"
	"time"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// referencedRecheckInterval is how long a Build that a Release still points at
// waits before its TTL is looked at again.
const referencedRecheckInterval = time.Hour

// expireFinishedBuild deletes a finished Build once it is older than the
// configured TTL and no Release, Job or FunctionVersion references it
// (ADR-0083 section 2, ADR-0085). Deletion is skipped while Config.UnreferencedTTL is zero.
func (r *BuildReconciler) expireFinishedBuild(ctx context.Context, b *paasv1beta1.Build) (ctrl.Result, error) {
	ttl := r.Config.UnreferencedTTL
	if ttl <= 0 || b.Status.CompletionTime == nil {
		return ctrl.Result{}, nil
	}
	if remaining := ttl - time.Since(b.Status.CompletionTime.Time); remaining > 0 {
		return ctrl.Result{RequeueAfter: remaining}, nil
	}

	referenced, err := r.isReferenced(ctx, b)
	if err != nil {
		return ctrl.Result{}, err
	}
	if referenced {
		return ctrl.Result{RequeueAfter: referencedRecheckInterval}, nil
	}
	if err := r.Delete(ctx, b); client.IgnoreNotFound(err) != nil {
		return ctrl.Result{}, fmt.Errorf("delete expired build: %w", err)
	}
	return ctrl.Result{}, nil
}

// referencedBuilds remembers, per Namespace, the Builds the last live listing
// found referenced, so rechecking many of them does not list the Namespace once
// per Build (SCALE-007). It is only ever trusted to keep a Build: a name it
// does not hold is looked up live, so a stale entry delays a deletion and never
// causes one. The zero value is ready to use.
type referencedBuilds struct {
	mu         sync.Mutex
	namespaces map[string]referencedNames
}

type referencedNames struct {
	names   map[string]bool
	expires time.Time
}

func (m *referencedBuilds) holds(namespace, name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.namespaces[namespace]
	return ok && time.Now().Before(e.expires) && e.names[name]
}

func (m *referencedBuilds) remember(namespace string, names map[string]bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for ns, e := range m.namespaces {
		if !now.Before(e.expires) {
			delete(m.namespaces, ns)
		}
	}
	if m.namespaces == nil {
		m.namespaces = map[string]referencedNames{}
	}
	m.namespaces[namespace] = referencedNames{names: names, expires: now.Add(referencedRecheckInterval)}
}

// isReferenced reads through the API reader rather than the informer cache: a
// stale cache must never make a Release's, Job's or FunctionVersion's Build look unreferenced.
func (r *BuildReconciler) isReferenced(ctx context.Context, b *paasv1beta1.Build) (bool, error) {
	if r.referenced.holds(b.Namespace, b.Name) {
		return true, nil
	}
	reader := r.APIReader
	if reader == nil {
		reader = r.Client
	}
	names := map[string]bool{}
	var releases paasv1beta1.ReleaseList
	if err := reader.List(ctx, &releases, client.InNamespace(b.Namespace)); err != nil {
		return false, fmt.Errorf("list releases: %w", err)
	}
	for i := range releases.Items {
		names[releases.Items[i].Spec.BuildRef] = true
	}
	var jobs paasv1beta1.JobList
	if err := reader.List(ctx, &jobs, client.InNamespace(b.Namespace)); err != nil {
		return false, fmt.Errorf("list jobs: %w", err)
	}
	for i := range jobs.Items {
		names[jobs.Items[i].Spec.BuildRef] = true
	}
	var versions paasv1beta1.FunctionVersionList
	if err := reader.List(ctx, &versions, client.InNamespace(b.Namespace)); err != nil {
		return false, fmt.Errorf("list function versions: %w", err)
	}
	for i := range versions.Items {
		names[versions.Items[i].Spec.BuildRef] = true
	}
	r.referenced.remember(b.Namespace, names)
	return names[b.Name], nil
}
