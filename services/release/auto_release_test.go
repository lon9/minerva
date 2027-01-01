package release_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/release"
)

const (
	testNewBuildID = "bld-bbbbbbbbbb"
	testConfigRef  = "cfg-aaaaaaaaaa"
)

func autoBuildApp(enabled bool) *paasv1beta1.Application {
	app := application(testAppID)
	app.Spec.AutoBuild = &paasv1beta1.AutoBuildSpec{Enabled: enabled, URL: "https://example.com/r.git", Branch: "main"}
	return app
}

func webhookBuild(name string) *paasv1beta1.Build {
	b := succeededBuild(name, testAppID)
	b.Labels = map[string]string{
		paasv1beta1.LabelProjectID: testProject, paasv1beta1.LabelEnvironmentID: testEnvID, paasv1beta1.LabelApplicationID: testAppID,
	}
	b.Annotations = map[string]string{paasv1beta1.AnnotationBuildTrigger: paasv1beta1.BuildTriggerWebhook}
	return b
}

// previousRelease is the Release a webhook Release is cloned from: it carries a
// config revision and a command so the clone is distinguishable from a blank one.
func previousRelease(name string, created time.Time) *paasv1beta1.Release {
	r := existingRelease(name, paasv1beta1.ReleasePhaseActive)
	r.CreationTimestamp = metav1.NewTime(created)
	r.Spec.ConfigRef = testConfigRef
	r.Spec.Container.Command = []string{"/app"}
	return r
}

func releasesOf(t *testing.T, c client.Client) []paasv1beta1.Release {
	t.Helper()
	var list paasv1beta1.ReleaseList
	require.NoError(t, c.List(context.Background(), &list, client.InNamespace(testNS)))
	return list.Items
}

func buildKey(name string) types.NamespacedName {
	return types.NamespacedName{Namespace: testNS, Name: name}
}

func TestService_ReleaseFromBuild_ClonesLatestReleaseWithTheNewBuild(t *testing.T) {
	// Arrange
	now := time.Now()
	older := previousRelease(testRelA, now.Add(-2*time.Hour))
	older.Spec.ConfigRef = "cfg-old"
	c := newClient(t, environment(testProject, true), autoBuildApp(true), webhookBuild(testNewBuildID),
		older, previousRelease(testRelB, now.Add(-time.Hour)))
	svc := release.NewService(c)

	// Act
	got, err := svc.ReleaseFromBuild(context.Background(), buildKey(testNewBuildID))

	// Assert
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, testNewBuildID, got.Spec.BuildRef)
	require.Equal(t, testConfigRef, got.Spec.ConfigRef)
	require.Equal(t, []string{"/app"}, got.Spec.Container.Command)
	require.Equal(t, int32(8080), got.Spec.Container.Port)
	require.Equal(t, testAppID, got.Spec.ApplicationRef)
}

func TestService_ReleaseFromBuild_DoesNothingWhenNotApplicable(t *testing.T) {
	now := time.Now()
	manual := webhookBuild(testNewBuildID)
	delete(manual.Annotations, paasv1beta1.AnnotationBuildTrigger)
	failed := webhookBuild(testNewBuildID)
	failed.Status.Phase = paasv1beta1.BuildPhaseFailed
	prev := func() client.Object { return previousRelease(testRelA, now) }
	tests := map[string][]client.Object{
		"build was not triggered by a webhook": {autoBuildApp(true), manual, prev()},
		"build has not succeeded":              {autoBuildApp(true), failed, prev()},
		"autoBuild is disabled":                {autoBuildApp(false), webhookBuild(testNewBuildID), prev()},
		"autoBuild is unset":                   {application(testAppID), webhookBuild(testNewBuildID), prev()},
		"application has no release yet":       {autoBuildApp(true), webhookBuild(testNewBuildID)},
	}
	for name, objs := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, append(objs, environment(testProject, true))...)
			before := len(releasesOf(t, c))

			// Act
			got, err := release.NewService(c).ReleaseFromBuild(context.Background(), buildKey(testNewBuildID))

			// Assert
			require.NoError(t, err)
			require.Nil(t, got)
			require.Len(t, releasesOf(t, c), before)
		})
	}
}

func TestService_ReleaseFromBuild_IsIdempotentPerBuild(t *testing.T) {
	// Arrange
	c := newClient(t, environment(testProject, true), autoBuildApp(true), webhookBuild(testNewBuildID), previousRelease(testRelA, time.Now()))
	svc := release.NewService(c)
	_, err := svc.ReleaseFromBuild(context.Background(), buildKey(testNewBuildID))
	require.NoError(t, err)

	// Act
	again, err := svc.ReleaseFromBuild(context.Background(), buildKey(testNewBuildID))

	// Assert
	require.NoError(t, err)
	require.Nil(t, again)
	require.Len(t, releasesOf(t, c), 2)
}

func TestService_ReleaseFromBuild_ActivatesOnlyWhenEnvironmentAutoActivates(t *testing.T) {
	tests := map[string]bool{
		"autoActivate=false leaves activeReleaseRef":  false,
		"autoActivate=true switches activeReleaseRef": true,
	}
	for name, autoActivate := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			env := environment(testProject, true)
			env.Spec.AutoActivate = autoActivate
			app := autoBuildApp(true)
			app.Spec.ActiveReleaseRef = testRelA
			c := newClient(t, env, app, webhookBuild(testNewBuildID), previousRelease(testRelA, time.Now()))

			// Act
			got, err := release.NewService(c).ReleaseFromBuild(context.Background(), buildKey(testNewBuildID))

			// Assert
			require.NoError(t, err)
			require.NotNil(t, got)
			var stored paasv1beta1.Application
			require.NoError(t, c.Get(context.Background(), buildKey(testAppID), &stored))
			want := testRelA
			if autoActivate {
				want = got.Name
			}
			require.Equal(t, want, stored.Spec.ActiveReleaseRef)
		})
	}
}

func TestAutoReleaseReconciler_Reconcile_CreatesReleaseAndIgnoresMissingBuild(t *testing.T) {
	// Arrange
	c := newClient(t, environment(testProject, true), autoBuildApp(true), webhookBuild(testNewBuildID), previousRelease(testRelA, time.Now()))
	r := &release.AutoReleaseReconciler{Service: release.NewService(c)}

	// Act
	_, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: buildKey(testNewBuildID)})
	_, missingErr := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: buildKey("bld-gone")})

	// Assert
	require.NoError(t, err)
	require.Len(t, releasesOf(t, c), 2)
	require.NoError(t, missingErr)
}

func TestService_ReleaseFromBuild_RetryAfterPartialFailureCreatesNoDuplicateAndStillActivates(t *testing.T) {
	// Arrange: the first attempt created the Release but crashed before activating
	// and before annotating the Build.
	env := environment(testProject, true)
	env.Spec.AutoActivate = true
	app := autoBuildApp(true)
	app.Spec.ActiveReleaseRef = testRelA
	c := newClient(t, env, app, webhookBuild(testNewBuildID), previousRelease(testRelA, time.Now()))
	svc := release.NewService(c)
	first, err := svc.ReleaseFromBuild(context.Background(), buildKey(testNewBuildID))
	require.NoError(t, err)
	var stored paasv1beta1.Application
	require.NoError(t, c.Get(context.Background(), buildKey(testAppID), &stored))
	stored.Spec.ActiveReleaseRef = testRelA
	require.NoError(t, c.Update(context.Background(), &stored))
	var b paasv1beta1.Build
	require.NoError(t, c.Get(context.Background(), buildKey(testNewBuildID), &b))
	delete(b.Annotations, "paas.dev/auto-release")
	require.NoError(t, c.Update(context.Background(), &b))

	// Act
	_, err = svc.ReleaseFromBuild(context.Background(), buildKey(testNewBuildID))

	// Assert
	require.NoError(t, err)
	require.Len(t, releasesOf(t, c), 2)
	require.NoError(t, c.Get(context.Background(), buildKey(testAppID), &stored))
	require.Equal(t, first.Name, stored.Spec.ActiveReleaseRef)
}

func TestService_ReleaseFromBuild_DoesNotActivateWhileARolloutIsInProgress(t *testing.T) {
	// Arrange
	env := environment(testProject, true)
	env.Spec.AutoActivate = true
	app := autoBuildApp(true)
	app.Spec.ActiveReleaseRef = testRelA
	rolling := previousRelease(testRelA, time.Now())
	rolling.Status.Phase = paasv1beta1.ReleasePhaseRollingOut
	c := newClient(t, env, app, webhookBuild(testNewBuildID), rolling)

	// Act
	_, err := release.NewService(c).ReleaseFromBuild(context.Background(), buildKey(testNewBuildID))

	// Assert
	require.ErrorIs(t, err, release.ErrRolloutInProgress)
	var stored paasv1beta1.Application
	require.NoError(t, c.Get(context.Background(), buildKey(testAppID), &stored))
	require.Equal(t, testRelA, stored.Spec.ActiveReleaseRef)
}

func TestService_ReleaseFromBuild_ClonesTheActiveReleaseRatherThanANewerFailedOne(t *testing.T) {
	// Arrange
	now := time.Now()
	active := previousRelease(testRelA, now.Add(-time.Hour))
	failed := previousRelease(testRelB, now)
	failed.Status.Phase = paasv1beta1.ReleasePhaseFailed
	failed.Spec.ConfigRef = "cfg-bad"
	app := autoBuildApp(true)
	app.Spec.ActiveReleaseRef = testRelA
	c := newClient(t, environment(testProject, true), app, webhookBuild(testNewBuildID), active, failed)

	// Act
	got, err := release.NewService(c).ReleaseFromBuild(context.Background(), buildKey(testNewBuildID))

	// Assert
	require.NoError(t, err)
	require.Equal(t, testConfigRef, got.Spec.ConfigRef)
}

func TestAutoReleaseReconciler_Reconcile_RequeuesWhileTheNamespaceIsNotReady(t *testing.T) {
	// Arrange
	c := newClient(t, environment(testProject, false), autoBuildApp(true), webhookBuild(testNewBuildID), previousRelease(testRelA, time.Now()))
	r := &release.AutoReleaseReconciler{Service: release.NewService(c)}

	// Act
	res, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: buildKey(testNewBuildID)})

	// Assert
	require.NoError(t, err)
	require.Positive(t, res.RequeueAfter)
}

func autoReleasedCondition(t *testing.T, c client.Client, name string) *metav1.Condition {
	t.Helper()
	var b paasv1beta1.Build
	require.NoError(t, c.Get(context.Background(), buildKey(name), &b))
	return apimeta.FindStatusCondition(b.Status.Conditions, paasv1beta1.ConditionBuildAutoReleased)
}

func TestService_ReleaseFromBuild_ReportsTheOutcomeOnTheBuildCondition(t *testing.T) {
	rolling := previousRelease(testRelA, time.Now())
	rolling.Status.Phase = paasv1beta1.ReleasePhaseRollingOut
	activating := func() *paasv1beta1.Environment {
		env := environment(testProject, true)
		env.Spec.AutoActivate = true
		return env
	}
	app := func() *paasv1beta1.Application {
		a := autoBuildApp(true)
		a.Spec.ActiveReleaseRef = testRelA
		return a
	}
	tests := map[string]struct {
		objs       []client.Object
		wantStatus metav1.ConditionStatus
		wantReason string
		wantErr    bool
	}{
		"success": {
			objs:       []client.Object{environment(testProject, true), autoBuildApp(true), webhookBuild(testNewBuildID), previousRelease(testRelA, time.Now())},
			wantStatus: metav1.ConditionTrue, wantReason: "Released",
		},
		"namespace not ready": {
			objs:       []client.Object{environment(testProject, false), autoBuildApp(true), webhookBuild(testNewBuildID), previousRelease(testRelA, time.Now())},
			wantStatus: metav1.ConditionFalse, wantReason: "NamespaceNotReady", wantErr: true,
		},
		"rollout in progress": {
			objs:       []client.Object{activating(), app(), webhookBuild(testNewBuildID), rolling},
			wantStatus: metav1.ConditionFalse, wantReason: "RolloutInProgress", wantErr: true,
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, tc.objs...)

			// Act
			_, err := release.NewService(c).ReleaseFromBuild(context.Background(), buildKey(testNewBuildID))

			// Assert
			require.Equal(t, tc.wantErr, err != nil)
			cond := autoReleasedCondition(t, c, testNewBuildID)
			require.NotNil(t, cond)
			require.Equal(t, tc.wantStatus, cond.Status)
			require.Equal(t, tc.wantReason, cond.Reason)
		})
	}
}

func TestService_ReleaseFromBuild_SetsNoConditionWhenNotApplicable(t *testing.T) {
	// Arrange
	c := newClient(t, environment(testProject, true), autoBuildApp(false), webhookBuild(testNewBuildID), previousRelease(testRelA, time.Now()))

	// Act
	_, err := release.NewService(c).ReleaseFromBuild(context.Background(), buildKey(testNewBuildID))

	// Assert
	require.NoError(t, err)
	require.Nil(t, autoReleasedCondition(t, c, testNewBuildID))
}

func TestService_ReleaseFromBuild_DoesNotActivateWhenTheActiveReleaseCameFromANewerBuild(t *testing.T) {
	tests := map[string]struct {
		activeBuildAge time.Duration // creation of the active Release's Build relative to the finishing Build; positive = newer
		wantActivated  bool
	}{
		"active release's build is newer, so the late finisher stays inactive": {activeBuildAge: time.Minute, wantActivated: false},
		"active release's build is older, so the new release is activated":     {activeBuildAge: -time.Minute, wantActivated: true},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			base := time.Now()
			env := environment(testProject, true)
			env.Spec.AutoActivate = true
			app := autoBuildApp(true)
			app.Spec.ActiveReleaseRef = testRelA
			finishing := webhookBuild(testNewBuildID)
			finishing.CreationTimestamp = metav1.NewTime(base)
			activeBuild := webhookBuild("bld-activeaaaa")
			activeBuild.CreationTimestamp = metav1.NewTime(base.Add(tc.activeBuildAge))
			active := previousRelease(testRelA, base)
			active.Spec.BuildRef = activeBuild.Name
			c := newClient(t, env, app, finishing, activeBuild, active)

			// Act
			got, err := release.NewService(c).ReleaseFromBuild(context.Background(), buildKey(testNewBuildID))

			// Assert
			require.NoError(t, err)
			require.NotNil(t, got, "the Release is created either way")
			var stored paasv1beta1.Application
			require.NoError(t, c.Get(context.Background(), buildKey(testAppID), &stored))
			if tc.wantActivated {
				require.Equal(t, got.Name, stored.Spec.ActiveReleaseRef)
			} else {
				require.Equal(t, testRelA, stored.Spec.ActiveReleaseRef)
			}
		})
	}
}
