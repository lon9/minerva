package devcluster

import (
	"context"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

// blackholedGitURL is an RFC 5737 TEST-NET-3 address: `git clone` hangs on it
// instead of failing fast, which keeps a Build Pod live for as long as needed.
const blackholedGitURL = "https://203.0.113.1/acme/web.git"

// pendingGitBuild creates a git Build that has not started a Pod yet.
func (c *cluster) pendingGitBuild(ctx context.Context, t *testing.T, projectID, namespace string, mutate ...func(*paasv1beta1.Build)) *paasv1beta1.Build {
	t.Helper()
	b := c.finishedBuild(ctx, t, projectID, namespace, mutate...)
	b.Status = paasv1beta1.BuildStatus{}
	require.NoError(t, c.ctrl.Status().Update(ctx, b))
	// An unfinished Build carries the label BuildService gives it; the admission lists only those.
	b.Labels[paasv1beta1.LabelBuildActive] = "true"
	require.NoError(t, c.ctrl.Update(ctx, b))
	return b
}

func (c *cluster) buildPodCount(ctx context.Context, t *testing.T, b *paasv1beta1.Build) int {
	t.Helper()
	var pods corev1.PodList
	require.NoError(t, c.ctrl.List(ctx, &pods, client.InNamespace(b.Namespace), client.MatchingLabels{"paas.dev/build-id": b.Name}))
	return len(pods.Items)
}

// TestBuildLimits_RealAPIServer verifies against a real kube-apiserver the two
// Build admission behaviours the fake client cannot: the per-Environment
// concurrency cap with FIFO waiting (ADR-0083) and the QuotaExceeded condition
// when a ResourceQuota rejects the Build Pod.
func TestBuildLimits_RealAPIServer(t *testing.T) {
	c := connectCluster(t)
	c.requireNoInClusterController(t, "build", "build-controller")
	ctx := context.Background()
	namespace := c.environment(ctx, t)
	projectID := uuid.New().String()

	r := c.buildReconciler(&recordingTagDeleter{})
	r.Config.UnreferencedTTL = 0
	r.Config.ConcurrencyPerEnv = 1
	r.Config.ConcurrencyGlobal = 100

	t.Run("the second build waits for the first one's slot", func(t *testing.T) {
		first := c.pendingGitBuild(ctx, t, projectID, namespace)
		time.Sleep(1100 * time.Millisecond) // creation timestamps have 1s resolution; FIFO needs distinct ones
		second := c.pendingGitBuild(ctx, t, projectID, namespace)
		reconcile := func(b *paasv1beta1.Build) ctrl.Result {
			res, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(b)})
			require.NoError(t, err)
			return res
		}

		reconcile(first)
		require.Equal(t, 1, c.buildPodCount(ctx, t, first), "the oldest build takes the only slot")

		res := reconcile(second)
		require.Zero(t, c.buildPodCount(ctx, t, second), "the environment is full, so no Pod yet")
		require.Positive(t, res.RequeueAfter, "a waiting build polls for a free slot")
		var got paasv1beta1.Build
		require.NoError(t, c.ctrl.Get(ctx, client.ObjectKeyFromObject(second), &got))
		require.Equal(t, paasv1beta1.BuildPhasePending, got.Status.Phase)
	})

	t.Run("the cluster-wide cap holds a build back although its own Environment is empty", func(t *testing.T) {
		global := c.buildReconciler(&recordingTagDeleter{})
		global.Config.UnreferencedTTL = 0
		global.Config.ConcurrencyPerEnv = 10
		// The cap counts every live Build Pod in the cluster, so let the ones other
		// subtests left behind finish before leaving exactly one slot.
		require.Eventually(t, func() bool {
			var pods corev1.PodList
			require.NoError(t, c.ctrl.List(ctx, &pods, client.HasLabels{build.LabelBuildID}))
			for _, p := range pods.Items {
				if p.Status.Phase != corev1.PodSucceeded && p.Status.Phase != corev1.PodFailed {
					return false
				}
			}
			return true
		}, time.Minute, time.Second)
		global.Config.ConcurrencyGlobal = 1

		// Hanging clones keep the first Pod live while the second is considered.
		hang := func(b *paasv1beta1.Build) { b.Spec.Source.Git.URL = blackholedGitURL }
		envA, envB := c.environment(ctx, t), c.environment(ctx, t)
		first := c.pendingGitBuild(ctx, t, projectID, envA, hang)
		time.Sleep(1100 * time.Millisecond)
		second := c.pendingGitBuild(ctx, t, projectID, envB, hang)

		_, err := global.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(first)})
		require.NoError(t, err)
		require.Equal(t, 1, c.buildPodCount(ctx, t, first))

		res, err := global.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(second)})
		require.NoError(t, err)
		require.Zero(t, c.buildPodCount(ctx, t, second), "envB has room, but the cluster is full")
		require.Positive(t, res.RequeueAfter)
	})

	t.Run("a Pod past its deadline fails the Build with reason Timeout", func(t *testing.T) {
		timed := c.buildReconciler(&recordingTagDeleter{})
		timed.Config.UnreferencedTTL = 0
		timed.Config.ConcurrencyPerEnv = 10
		timed.Config.ConcurrencyGlobal = 100
		timed.Config.MaxTimeout = 5 * time.Second
		b := c.pendingGitBuild(ctx, t, projectID, c.environment(ctx, t), func(b *paasv1beta1.Build) {
			b.Spec.TimeoutSeconds = 3600             // above the configured maximum, so it is clamped
			b.Spec.Source.Git.URL = blackholedGitURL // still cloning when the deadline hits
		})
		req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(b)}

		_, err := timed.Reconcile(ctx, req)
		require.NoError(t, err)
		var pods corev1.PodList
		require.NoError(t, c.ctrl.List(ctx, &pods, client.InNamespace(b.Namespace), client.MatchingLabels{"paas.dev/build-id": b.Name}))
		require.Len(t, pods.Items, 1)
		require.NotNil(t, pods.Items[0].Spec.ActiveDeadlineSeconds)
		require.EqualValues(t, 5, *pods.Items[0].Spec.ActiveDeadlineSeconds)

		// The kubelet, not the controller, enforces the deadline.
		require.Eventually(t, func() bool {
			var pod corev1.Pod
			if err := c.ctrl.Get(ctx, client.ObjectKeyFromObject(&pods.Items[0]), &pod); err != nil {
				return false
			}
			return pod.Status.Phase == corev1.PodFailed && pod.Status.Reason == "DeadlineExceeded"
		}, 2*time.Minute, time.Second)

		_, err = timed.Reconcile(ctx, req)
		require.NoError(t, err)
		var got paasv1beta1.Build
		require.NoError(t, c.ctrl.Get(ctx, req.NamespacedName, &got))
		require.Equal(t, paasv1beta1.BuildPhaseFailed, got.Status.Phase)
		failed := apimeta.FindStatusCondition(got.Status.Conditions, paasv1beta1.ConditionBuildSucceeded)
		require.NotNil(t, failed)
		require.Equal(t, "Timeout", failed.Reason)
	})

	t.Run("a ResourceQuota rejection sets QuotaExceeded and clears once a Pod fits", func(t *testing.T) {
		quotaNamespace := c.environment(ctx, t) // its own Environment: the cap above must not apply
		quota := &corev1.ResourceQuota{
			Name: "build-limit-test", Namespace: quotaNamespace,
			Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("0")}},
		}
		require.NoError(t, c.ctrl.Create(ctx, quota))
		b := c.pendingGitBuild(ctx, t, projectID, quotaNamespace)
		req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(b)}
		condition := func() *metav1.Condition {
			var got paasv1beta1.Build
			require.NoError(t, c.ctrl.Get(ctx, req.NamespacedName, &got))
			require.Equal(t, paasv1beta1.BuildPhasePending, got.Status.Phase)
			return apimeta.FindStatusCondition(got.Status.Conditions, paasv1beta1.ConditionBuildQuotaExceeded)
		}

		res, err := r.Reconcile(ctx, req)
		require.NoError(t, err)
		require.Positive(t, res.RequeueAfter, "quota frees up later, so the build retries")
		require.Zero(t, c.buildPodCount(ctx, t, b))
		cond := condition()
		require.NotNil(t, cond)
		require.Equal(t, metav1.ConditionTrue, cond.Status)

		require.NoError(t, c.ctrl.Delete(ctx, quota))
		_, err = r.Reconcile(ctx, req)
		require.NoError(t, err)
		require.Equal(t, 1, c.buildPodCount(ctx, t, b))
		cond = condition()
		require.NotNil(t, cond)
		require.Equal(t, metav1.ConditionFalse, cond.Status)
	})

	t.Run("the build step's requests and limits land on the real Pod", func(t *testing.T) {
		buildStepResources := func(t *testing.T, r *build.BuildReconciler) corev1.ResourceRequirements {
			t.Helper()
			b := c.pendingGitBuild(ctx, t, projectID, c.environment(ctx, t))
			_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(b)})
			require.NoError(t, err)
			var pods corev1.PodList
			require.NoError(t, c.ctrl.List(ctx, &pods, client.InNamespace(b.Namespace), client.MatchingLabels{"paas.dev/build-id": b.Name}))
			require.Len(t, pods.Items, 1)
			for _, container := range pods.Items[0].Spec.InitContainers {
				if container.Name == "build" {
					return container.Resources
				}
			}
			require.Fail(t, "the Pod has no build step")
			return corev1.ResourceRequirements{}
		}

		t.Run("ADR-0083 defaults when nothing is configured", func(t *testing.T) {
			got := buildStepResources(t, r)
			require.True(t, resource.MustParse("500m").Equal(got.Requests[corev1.ResourceCPU]))
			require.True(t, resource.MustParse("4Gi").Equal(got.Limits[corev1.ResourceMemory]))
			require.True(t, resource.MustParse("10Gi").Equal(got.Limits[corev1.ResourceEphemeralStorage]))
		})

		t.Run("configured values override the defaults", func(t *testing.T) {
			configured := c.buildReconciler(&recordingTagDeleter{})
			configured.Config.UnreferencedTTL = 0
			configured.Config.BuildRequests = corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("250m")}
			configured.Config.BuildLimits = corev1.ResourceList{
				corev1.ResourceCPU:              resource.MustParse("1"),
				corev1.ResourceEphemeralStorage: resource.MustParse("3Gi"),
			}
			got := buildStepResources(t, configured)
			require.True(t, resource.MustParse("250m").Equal(got.Requests[corev1.ResourceCPU]))
			require.True(t, resource.MustParse("1").Equal(got.Limits[corev1.ResourceCPU]))
			require.True(t, resource.MustParse("3Gi").Equal(got.Limits[corev1.ResourceEphemeralStorage]))
		})
	})
}

// TestBuildQueueCap_RealAPIServer verifies against a real kube-apiserver that
// TriggerBuild counts the Environment's unfinished Builds and refuses at the
// cap (ADR-0083), while a finished Build frees its slot.
func TestBuildQueueCap_RealAPIServer(t *testing.T) {
	c := connectCluster(t)
	c.requireNoInClusterController(t, "build", "build-controller")
	ctx := context.Background()
	projectID, environmentID := c.environmentIDs(ctx, t)
	otherProjectID, otherEnvironmentID := c.environmentIDs(ctx, t)
	svc := build.NewService(c.ctrl, build.WithMaxQueuedPerEnvironment(2))

	trigger := func(projectID, environmentID string) (*paasv1beta1.Build, error) {
		return svc.TriggerBuild(ctx, build.TriggerInput{
			ProjectID: projectID, EnvironmentID: environmentID, DestinationRepository: "web",
			Source:  paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceGit, Git: &paasv1beta1.GitSource{URL: blackholedGitURL, Ref: "main"}},
			Builder: paasv1beta1.BuilderBuildKit,
		})
	}

	first, err := trigger(projectID, environmentID)
	require.NoError(t, err)
	_, err = trigger(projectID, environmentID)
	require.NoError(t, err)

	_, err = trigger(projectID, environmentID)
	require.ErrorIs(t, err, build.ErrBuildQueueFull)

	_, err = trigger(otherProjectID, otherEnvironmentID)
	require.NoError(t, err, "the cap is per Environment")

	first.Status.Phase = paasv1beta1.BuildPhaseFailed
	require.NoError(t, c.ctrl.Status().Update(ctx, first))
	_, err = trigger(projectID, environmentID)
	require.NoError(t, err, "a finished Build frees its slot")
}
