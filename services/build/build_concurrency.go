package build

import (
	"context"
	"fmt"
	"sort"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	// defaultConcurrencyPerEnv and defaultConcurrencyGlobal are ADR-0083's
	// simultaneous Build Pod limits when the configuration leaves them unset.
	defaultConcurrencyPerEnv = 2
	defaultConcurrencyGlobal = 10

	// queuedRecheckInterval is how often a waiting Build looks for a free slot
	// as a fallback. The normal wake-up is WaitingBuildsOnPodRelease, fired when
	// a Build Pod finishes or is deleted; this only covers a missed event.
	queuedRecheckInterval = time.Minute
)

func (c ReconcilerConfig) concurrency() (perEnv, global int) {
	perEnv, global = c.ConcurrencyPerEnv, c.ConcurrencyGlobal
	if perEnv <= 0 {
		perEnv = defaultConcurrencyPerEnv
	}
	if global <= 0 {
		global = defaultConcurrencyGlobal
	}
	return perEnv, global
}

// admitted reports whether b may start its Pod now (ADR-0083). Waiting Builds
// are served oldest first; a Build whose Environment is full is skipped rather
// than allowed to hold up other Environments. It reads through the API reader:
// a stale cache must not let two reconciles both take the last slot.
func (r *BuildReconciler) admitted(ctx context.Context, b *paasv1beta1.Build) (bool, error) {
	reader := r.APIReader
	if reader == nil {
		reader = r.Client
	}
	var pods corev1.PodList
	if err := reader.List(ctx, &pods, client.HasLabels{LabelBuildID}); err != nil {
		return false, fmt.Errorf("list build pods: %w", err)
	}
	var builds paasv1beta1.BuildList
	// Only unfinished Builds can be waiting; listing every Build would make each
	// admission cost grow with the finished ones kept for their retention (IMP-18).
	if err := reader.List(ctx, &builds, client.MatchingLabels{paasv1beta1.LabelBuildActive: "true"}); err != nil {
		return false, fmt.Errorf("list builds: %w", err)
	}

	perEnv, global := r.Config.concurrency()
	envSlots := map[string]int{}
	hasPod := map[client.ObjectKey]bool{}
	globalSlots := global
	for i := range pods.Items {
		p := &pods.Items[i]
		hasPod[client.ObjectKey{Namespace: p.Namespace, Name: p.Labels[LabelBuildID]}] = true
		if p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed {
			continue
		}
		envSlots[p.Namespace]--
		globalSlots--
	}

	var waiting []*paasv1beta1.Build
	for i := range builds.Items {
		w := &builds.Items[i]
		if !isTerminal(w.Status.Phase) && w.Spec.Source.Type == paasv1beta1.BuildSourceGit && !hasPod[client.ObjectKeyFromObject(w)] {
			waiting = append(waiting, w)
		}
	}
	sort.Slice(waiting, func(i, j int) bool {
		a, b := waiting[i], waiting[j]
		if !a.CreationTimestamp.Equal(&b.CreationTimestamp) {
			return a.CreationTimestamp.Before(&b.CreationTimestamp)
		}
		if a.Namespace != b.Namespace {
			return a.Namespace < b.Namespace
		}
		return a.Name < b.Name
	})

	for _, w := range waiting {
		if perEnv+envSlots[w.Namespace] <= 0 || globalSlots <= 0 {
			if client.ObjectKeyFromObject(w) == client.ObjectKeyFromObject(b) {
				return false, nil
			}
			continue
		}
		envSlots[w.Namespace]--
		globalSlots--
		if client.ObjectKeyFromObject(w) == client.ObjectKeyFromObject(b) {
			return true, nil
		}
	}
	// b was not waiting: its Pod already exists, so starting it is a no-op.
	return true, nil
}

// WaitingBuildsOnPodRelease maps a Build Pod event to the Builds that may now
// fit: when a Pod finishes or is deleted a slot frees up, so every unfinished
// git Build that has no Pod yet is enqueued (IMP-18). Pods still running or
// pending hold their slot, and non-Build Pods are ignored. A failed LIST yields
// nothing; the queuedRecheckInterval fallback then picks the Build up.
func WaitingBuildsOnPodRelease(ctx context.Context, c client.Reader, obj client.Object) []reconcile.Request {
	pod, ok := obj.(*corev1.Pod)
	if !ok || pod.Labels[LabelBuildID] == "" {
		return nil
	}
	if pod.DeletionTimestamp == nil && pod.Status.Phase != corev1.PodSucceeded && pod.Status.Phase != corev1.PodFailed {
		return nil
	}
	var pods corev1.PodList
	if err := c.List(ctx, &pods, client.HasLabels{LabelBuildID}); err != nil {
		return nil
	}
	hasPod := map[client.ObjectKey]bool{}
	for i := range pods.Items {
		p := &pods.Items[i]
		hasPod[client.ObjectKey{Namespace: p.Namespace, Name: p.Labels[LabelBuildID]}] = true
	}
	var builds paasv1beta1.BuildList
	if err := c.List(ctx, &builds, client.MatchingLabels{paasv1beta1.LabelBuildActive: "true"}); err != nil {
		return nil
	}
	var reqs []reconcile.Request
	for i := range builds.Items {
		w := &builds.Items[i]
		if isTerminal(w.Status.Phase) || w.Spec.Source.Type != paasv1beta1.BuildSourceGit || hasPod[client.ObjectKeyFromObject(w)] {
			continue
		}
		reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(w)})
	}
	return reqs
}
