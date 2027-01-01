package devcluster

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/services/build"
	"github.com/lon9/minerva/services/release"
)

const (
	buildControllerSA = "build-controller"
	digestA           = "registry.example.test/web@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	digestB           = "registry.example.test/web@sha256:fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
)

func (c *cluster) succeed(ctx context.Context, t *testing.T, b *paasv1beta1.Build, image string) {
	t.Helper()
	b.Status.Phase = paasv1beta1.BuildPhaseSucceeded
	b.Status.ImageRef = image
	require.NoError(t, c.ctrl.Status().Update(ctx, b))
}

// A successful webhook Build is released by build-controller under its own
// ServiceAccount (ADR-0084): the latest Release is cloned onto the new Build,
// Environment.autoActivate points the Application at it, and the Build records
// the outcome. This runs against a real apiserver so the RBAC in
// workload-rbac/build and the optimistic status patch are exercised.
func TestAutoRelease_SucceededWebhookBuildIsReleasedAndActivatedAsBuildController(t *testing.T) {
	c := connectCluster(t)
	c.requireNoInClusterController(t, "build", "build-controller")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// Arrange: an Application that already has a Release, in an autoActivate Environment.
	projectID, environmentID := c.environmentIDs(ctx, t)
	namespace := paasv1beta1.NamespaceName(environmentID)
	var env paasv1beta1.Environment
	require.NoError(t, c.ctrl.Get(ctx, types.NamespacedName{Name: namespace}, &env))
	env.Spec.AutoActivate = true
	require.NoError(t, c.ctrl.Update(ctx, &env))

	app := &paasv1beta1.Application{
		Name: workloadid.New(workloadid.Application), Namespace: namespace,
		Labels: map[string]string{paasv1beta1.LabelProjectID: projectID, paasv1beta1.LabelEnvironmentID: environmentID},
		Spec: paasv1beta1.ApplicationSpec{
			Name: "auto-release", DisplayName: "auto-release", Kind: paasv1beta1.ApplicationKindWeb,
			AutoBuild: &paasv1beta1.AutoBuildSpec{Enabled: true, URL: "https://git.example.test/acme/web.git", Branch: "main", Builder: paasv1beta1.BuilderBuildKit},
		},
	}
	require.NoError(t, c.ctrl.Create(ctx, app))
	source := paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceGit, Git: &paasv1beta1.GitSource{URL: app.Spec.AutoBuild.URL, Ref: "main"}}

	first, err := build.NewService(c.ctrl).TriggerBuild(ctx, build.TriggerInput{
		ProjectID: projectID, EnvironmentID: environmentID, ApplicationID: app.Name, Source: source, Builder: paasv1beta1.BuilderBuildKit,
	})
	require.NoError(t, err)
	c.succeed(ctx, t, first, digestA)
	template, err := release.NewService(c.ctrl).CreateRelease(ctx, release.CreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, ApplicationID: app.Name, BuildID: first.Name,
		Container: paasv1beta1.ContainerSpec{Port: 8080, Env: []paasv1beta1.EnvVar{{Name: "MODE", Value: "prod"}}},
	})
	require.NoError(t, err)

	// A push arrives: only the webhook ServiceAccount may create the webhook-triggered Build.
	webhookBuild, err := build.NewService(c.webhookClient(ctx, t)).TriggerBuild(ctx, build.TriggerInput{
		ProjectID: projectID, EnvironmentID: environmentID, ApplicationID: app.Name, Source: source,
		Builder: paasv1beta1.BuilderBuildKit, Trigger: paasv1beta1.BuildTriggerWebhook,
	})
	require.NoError(t, err)
	c.succeed(ctx, t, webhookBuild, digestB)

	// Act: build-controller's reconciler body, as its own ServiceAccount.
	bc := c.serviceAccountClient(ctx, t, buildControllerSA, "build")
	released, err := release.NewService(bc).ReleaseFromBuild(ctx, client.ObjectKeyFromObject(webhookBuild))

	// Assert: the new Release clones the template's container onto the new Build.
	require.NoError(t, err)
	require.NotNil(t, released)
	require.Equal(t, webhookBuild.Name, released.Spec.BuildRef)
	require.Equal(t, template.Spec.Container, released.Spec.Container)
	require.Equal(t, app.UID, released.OwnerReferences[0].UID)

	// Assert: autoActivate switched the Application over.
	require.NoError(t, c.ctrl.Get(ctx, client.ObjectKeyFromObject(app), app))
	require.Equal(t, released.Name, app.Spec.ActiveReleaseRef)

	// Assert: the Build records the result, and a second pass is a no-op.
	var got paasv1beta1.Build
	require.NoError(t, c.ctrl.Get(ctx, client.ObjectKeyFromObject(webhookBuild), &got))
	require.Equal(t, released.Name, got.Annotations["paas.dev/auto-release"])
	cond := findCondition(got.Status.Conditions, paasv1beta1.ConditionBuildAutoReleased)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionTrue, cond.Status)
	again, err := release.NewService(bc).ReleaseFromBuild(ctx, client.ObjectKeyFromObject(webhookBuild))
	require.NoError(t, err)
	require.Nil(t, again)
}

func findCondition(conds []metav1.Condition, t string) *metav1.Condition {
	for i := range conds {
		if conds[i].Type == t {
			return &conds[i]
		}
	}
	return nil
}

// While another Release is rolling out, auto-activation is refused with
// ErrRolloutInProgress (ADR-0084). The Release for the Build is already created
// at that point, so the retry must reuse it rather than create a second one,
// and must switch the Application over once the rollout has finished.
func TestAutoRelease_RetriesWhileARolloutIsInProgressWithoutDuplicatingTheRelease(t *testing.T) {
	c := connectCluster(t)
	c.requireNoInClusterController(t, "build", "build-controller")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// Arrange: an autoActivate Environment, an Application whose first Release is rolling out.
	projectID, environmentID := c.environmentIDs(ctx, t)
	namespace := paasv1beta1.NamespaceName(environmentID)
	var env paasv1beta1.Environment
	require.NoError(t, c.ctrl.Get(ctx, types.NamespacedName{Name: namespace}, &env))
	env.Spec.AutoActivate = true
	require.NoError(t, c.ctrl.Update(ctx, &env))
	app := &paasv1beta1.Application{
		Name: workloadid.New(workloadid.Application), Namespace: namespace,
		Labels: map[string]string{paasv1beta1.LabelProjectID: projectID, paasv1beta1.LabelEnvironmentID: environmentID},
		Spec: paasv1beta1.ApplicationSpec{
			Name: "auto-release-retry", DisplayName: "auto-release-retry", Kind: paasv1beta1.ApplicationKindWeb,
			AutoBuild: &paasv1beta1.AutoBuildSpec{Enabled: true, URL: "https://git.example.test/acme/web.git", Branch: "main", Builder: paasv1beta1.BuilderBuildKit},
		},
	}
	require.NoError(t, c.ctrl.Create(ctx, app))
	source := paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceGit, Git: &paasv1beta1.GitSource{URL: app.Spec.AutoBuild.URL, Ref: "main"}}
	first, err := build.NewService(c.ctrl).TriggerBuild(ctx, build.TriggerInput{
		ProjectID: projectID, EnvironmentID: environmentID, ApplicationID: app.Name, Source: source, Builder: paasv1beta1.BuilderBuildKit,
	})
	require.NoError(t, err)
	c.succeed(ctx, t, first, digestA)
	rolling, err := release.NewService(c.ctrl).CreateRelease(ctx, release.CreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, ApplicationID: app.Name, BuildID: first.Name,
		Container: paasv1beta1.ContainerSpec{Port: 8080},
	})
	require.NoError(t, err)
	rolling.Status.Phase = paasv1beta1.ReleasePhaseRollingOut
	require.NoError(t, c.ctrl.Status().Update(ctx, rolling))

	webhookBuild, err := build.NewService(c.webhookClient(ctx, t)).TriggerBuild(ctx, build.TriggerInput{
		ProjectID: projectID, EnvironmentID: environmentID, ApplicationID: app.Name, Source: source,
		Builder: paasv1beta1.BuilderBuildKit, Trigger: paasv1beta1.BuildTriggerWebhook,
	})
	require.NoError(t, err)
	c.succeed(ctx, t, webhookBuild, digestB)
	bc := c.serviceAccountClient(ctx, t, buildControllerSA, "build")
	key := client.ObjectKeyFromObject(webhookBuild)

	// Act: the first pass runs while the rollout is in progress.
	_, err = release.NewService(bc).ReleaseFromBuild(ctx, key)

	// Assert: refused and reported, Application untouched.
	require.ErrorIs(t, err, release.ErrRolloutInProgress)
	var got paasv1beta1.Build
	require.NoError(t, c.ctrl.Get(ctx, key, &got))
	cond := findCondition(got.Status.Conditions, paasv1beta1.ConditionBuildAutoReleased)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	require.Equal(t, "RolloutInProgress", cond.Reason)
	require.Empty(t, got.Annotations["paas.dev/auto-release"])
	require.NoError(t, c.ctrl.Get(ctx, client.ObjectKeyFromObject(app), app))
	require.Empty(t, app.Spec.ActiveReleaseRef)

	// Act: the rollout finishes and the reconcile retries.
	require.NoError(t, c.ctrl.Get(ctx, client.ObjectKeyFromObject(rolling), rolling))
	rolling.Status.Phase = paasv1beta1.ReleasePhaseActive
	require.NoError(t, c.ctrl.Status().Update(ctx, rolling))
	released, err := release.NewService(bc).ReleaseFromBuild(ctx, key)

	// Assert: the Release left by the first pass is reused and activated, and no duplicate exists.
	require.NoError(t, err)
	require.NotNil(t, released)
	require.NoError(t, c.ctrl.Get(ctx, client.ObjectKeyFromObject(app), app))
	require.Equal(t, released.Name, app.Spec.ActiveReleaseRef)
	var releases paasv1beta1.ReleaseList
	require.NoError(t, c.ctrl.List(ctx, &releases, client.InNamespace(namespace),
		client.MatchingLabels{paasv1beta1.LabelApplicationID: app.Name}))
	require.Len(t, releases.Items, 2)
	require.NoError(t, c.ctrl.Get(ctx, key, &got))
	require.Equal(t, released.Name, got.Annotations["paas.dev/auto-release"])
}

// A Build that finishes after a newer one must not roll the Application back: its
// Release is created, but activeReleaseRef stays on the newer Build's Release.
func TestAutoRelease_LateFinishingOlderBuildDoesNotRollBackTheActiveRelease(t *testing.T) {
	c := connectCluster(t)
	c.requireNoInClusterController(t, "build", "build-controller")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// Arrange: an autoActivate Environment and an Application with a first Release.
	projectID, environmentID := c.environmentIDs(ctx, t)
	namespace := paasv1beta1.NamespaceName(environmentID)
	var env paasv1beta1.Environment
	require.NoError(t, c.ctrl.Get(ctx, types.NamespacedName{Name: namespace}, &env))
	env.Spec.AutoActivate = true
	require.NoError(t, c.ctrl.Update(ctx, &env))
	app := &paasv1beta1.Application{
		Name: workloadid.New(workloadid.Application), Namespace: namespace,
		Labels: map[string]string{paasv1beta1.LabelProjectID: projectID, paasv1beta1.LabelEnvironmentID: environmentID},
		Spec: paasv1beta1.ApplicationSpec{
			Name: "auto-release-late", DisplayName: "auto-release-late", Kind: paasv1beta1.ApplicationKindWeb,
			AutoBuild: &paasv1beta1.AutoBuildSpec{Enabled: true, URL: "https://git.example.test/acme/web.git", Branch: "main", Builder: paasv1beta1.BuilderBuildKit},
		},
	}
	require.NoError(t, c.ctrl.Create(ctx, app))
	source := paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceGit, Git: &paasv1beta1.GitSource{URL: app.Spec.AutoBuild.URL, Ref: "main"}}
	first, err := build.NewService(c.ctrl).TriggerBuild(ctx, build.TriggerInput{
		ProjectID: projectID, EnvironmentID: environmentID, ApplicationID: app.Name, Source: source, Builder: paasv1beta1.BuilderBuildKit,
	})
	require.NoError(t, err)
	c.succeed(ctx, t, first, digestA)
	_, err = release.NewService(c.ctrl).CreateRelease(ctx, release.CreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, ApplicationID: app.Name, BuildID: first.Name,
		Container: paasv1beta1.ContainerSpec{Port: 8080},
	})
	require.NoError(t, err)

	// Two pushes arrive; the older Build is created first but finishes last.
	wh := build.NewService(c.webhookClient(ctx, t))
	trigger := build.TriggerInput{
		ProjectID: projectID, EnvironmentID: environmentID, ApplicationID: app.Name, Source: source,
		Builder: paasv1beta1.BuilderBuildKit, Trigger: paasv1beta1.BuildTriggerWebhook,
	}
	older, err := wh.TriggerBuild(ctx, trigger)
	require.NoError(t, err)
	// CreationTimestamp has one-second resolution.
	time.Sleep(1100 * time.Millisecond)
	newer, err := wh.TriggerBuild(ctx, trigger)
	require.NoError(t, err)
	bc := c.serviceAccountClient(ctx, t, buildControllerSA, "build")

	// Act: the newer Build finishes and is released first, then the older one.
	c.succeed(ctx, t, newer, digestB)
	newerRelease, err := release.NewService(bc).ReleaseFromBuild(ctx, client.ObjectKeyFromObject(newer))
	require.NoError(t, err)
	require.NotNil(t, newerRelease)
	c.succeed(ctx, t, older, digestA)
	olderRelease, err := release.NewService(bc).ReleaseFromBuild(ctx, client.ObjectKeyFromObject(older))

	// Assert: the older Build still gets its Release, but the Application stays on the newer one.
	require.NoError(t, err)
	require.NotNil(t, olderRelease)
	require.NoError(t, c.ctrl.Get(ctx, client.ObjectKeyFromObject(app), app))
	require.Equal(t, newerRelease.Name, app.Spec.ActiveReleaseRef)
	var got paasv1beta1.Build
	require.NoError(t, c.ctrl.Get(ctx, client.ObjectKeyFromObject(older), &got))
	require.Equal(t, olderRelease.Name, got.Annotations["paas.dev/auto-release"])
}

// The same release as above, but driven the way production drives it: a real controller-runtime
// Manager running AutoReleaseReconciler under build-controller's own ServiceAccount, watching
// Builds through its informer. Nothing calls ReleaseFromBuild by hand, so the watch RBAC
// (workload-rbac/build) and the reconcile wiring are what get the Release created.
func TestAutoRelease_ManagerWatchReleasesASucceededWebhookBuild(t *testing.T) {
	c := connectCluster(t)
	c.requireNoInClusterController(t, "build", "build-controller")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// Arrange: an autoActivate Environment, an Application with a first Release.
	projectID, environmentID := c.environmentIDs(ctx, t)
	namespace := paasv1beta1.NamespaceName(environmentID)
	var env paasv1beta1.Environment
	require.NoError(t, c.ctrl.Get(ctx, types.NamespacedName{Name: namespace}, &env))
	env.Spec.AutoActivate = true
	require.NoError(t, c.ctrl.Update(ctx, &env))
	app := &paasv1beta1.Application{
		Name: workloadid.New(workloadid.Application), Namespace: namespace,
		Labels: map[string]string{paasv1beta1.LabelProjectID: projectID, paasv1beta1.LabelEnvironmentID: environmentID},
		Spec: paasv1beta1.ApplicationSpec{
			Name: "auto-release-manager", DisplayName: "auto-release-manager", Kind: paasv1beta1.ApplicationKindWeb,
			AutoBuild: &paasv1beta1.AutoBuildSpec{Enabled: true, URL: "https://git.example.test/acme/web.git", Branch: "main", Builder: paasv1beta1.BuilderBuildKit},
		},
	}
	require.NoError(t, c.ctrl.Create(ctx, app))
	source := paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceGit, Git: &paasv1beta1.GitSource{URL: app.Spec.AutoBuild.URL, Ref: "main"}}
	first, err := build.NewService(c.ctrl).TriggerBuild(ctx, build.TriggerInput{
		ProjectID: projectID, EnvironmentID: environmentID, ApplicationID: app.Name, Source: source, Builder: paasv1beta1.BuilderBuildKit,
	})
	require.NoError(t, err)
	c.succeed(ctx, t, first, digestA)
	_, err = release.NewService(c.ctrl).CreateRelease(ctx, release.CreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, ApplicationID: app.Name, BuildID: first.Name,
		Container: paasv1beta1.ContainerSpec{Port: 8080},
	})
	require.NoError(t, err)

	// Act: build-controller's manager starts, then a webhook Build succeeds.
	bcCfg := c.serviceAccountConfig(ctx, t, buildControllerSA, "build")
	mgr, err := ctrl.NewManager(bcCfg, ctrl.Options{
		Scheme:  c.ctrl.Scheme(),
		Metrics: metricsserver.Options{BindAddress: "0"},
		// Namespaces come and go across tests, so cache only what this Application owns.
		Cache: cache.Options{DefaultNamespaces: map[string]cache.Config{namespace: {}}},
	})
	require.NoError(t, err)
	require.NoError(t, (&release.AutoReleaseReconciler{Service: release.NewService(mgr.GetClient())}).SetupWithManager(mgr))
	mgrCtx, stopMgr := context.WithCancel(ctx)
	managerDone := make(chan error, 1)
	go func() { managerDone <- mgr.Start(mgrCtx) }()
	t.Cleanup(func() {
		stopMgr()
		require.NoError(t, <-managerDone)
	})
	require.True(t, mgr.GetCache().WaitForCacheSync(ctx))

	webhookBuild, err := build.NewService(c.webhookClient(ctx, t)).TriggerBuild(ctx, build.TriggerInput{
		ProjectID: projectID, EnvironmentID: environmentID, ApplicationID: app.Name, Source: source,
		Builder: paasv1beta1.BuilderBuildKit, Trigger: paasv1beta1.BuildTriggerWebhook,
	})
	require.NoError(t, err)
	c.succeed(ctx, t, webhookBuild, digestB)

	// Assert: the manager notices the status change on its own and releases + activates.
	require.Eventually(t, func() bool {
		var got paasv1beta1.Build
		if err := c.ctrl.Get(ctx, client.ObjectKeyFromObject(webhookBuild), &got); err != nil {
			return false
		}
		return got.Annotations["paas.dev/auto-release"] != ""
	}, 30*time.Second, 500*time.Millisecond, "manager never released the succeeded Build")
	var got paasv1beta1.Build
	require.NoError(t, c.ctrl.Get(ctx, client.ObjectKeyFromObject(webhookBuild), &got))
	require.NoError(t, c.ctrl.Get(ctx, client.ObjectKeyFromObject(app), app))
	require.Equal(t, got.Annotations["paas.dev/auto-release"], app.Spec.ActiveReleaseRef)
	cond := findCondition(got.Status.Conditions, paasv1beta1.ConditionBuildAutoReleased)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionTrue, cond.Status)
}
