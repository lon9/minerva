package verify_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
)

func endToEnd(t *testing.T, c *tenantCluster) preflight.Check {
	t.Helper()
	return status(t, c.run(context.Background(), withImage).Checks, "end-to-end")
}

func wantEndToEndFailure(t *testing.T, check preflight.Check, details ...string) {
	t.Helper()
	if check.Status != preflight.StatusFail {
		t.Fatalf("end-to-end = %+v, want a failure", check)
	}
	for _, detail := range details {
		if !strings.Contains(check.Detail, detail) {
			t.Errorf("end-to-end = %q, want it to mention %q", check.Detail, detail)
		}
	}
}

// The chain a tenant's Application goes through in its cluster: the
// build-controller records the image, and the orchestrator runs the Release.
func TestEndToEnd_RunsAWorkerFromAnExistingImageBuildAndDeletesIt(t *testing.T) {
	c := newTenantCluster(t)

	check := endToEnd(t, c)

	if check.Status != preflight.StatusPass {
		t.Fatalf("end-to-end = %+v", check)
	}
	if len(c.builds) != 1 || len(c.releases) != 1 || len(c.applications) != 1 {
		t.Fatalf("builds %d, releases %d, applications %d", len(c.builds), len(c.releases), len(c.applications))
	}
	build, release, app := c.builds[0], c.releases[0], c.applications[0]
	if s := build.Spec.Source; s.Type != paasv1beta1.BuildSourceImage || s.ExistingImage != probeImage {
		t.Errorf("source = %+v", s)
	}
	if build.Spec.Destination.Repository == "" {
		t.Error("the Build has no destination repository, which the CRD requires")
	}
	if app.Spec.Kind != paasv1beta1.ApplicationKindWorker || app.Spec.ActiveReleaseRef != release.Name {
		t.Errorf("application = %+v", app.Spec)
	}
	if release.Spec.ApplicationRef != app.Name || release.Spec.BuildRef != build.Name ||
		release.Spec.RolloutStrategy.Type != paasv1beta1.RolloutRollingUpdate {
		t.Errorf("release = %+v", release.Spec)
	}
	if got := release.Spec.Container; !slices.Equal(got.Args, []string{"serve"}) || got.Port != 0 {
		t.Errorf("container = %+v", got)
	}
	// All three are in the Namespace of one test Environment, and name it: the
	// orchestrator puts these IDs on the Pods, and the build-controller reads
	// the Project's.
	for _, obj := range []client.Object{build, release, app} {
		projectID := obj.GetLabels()[paasv1beta1.LabelProjectID]
		environmentID := obj.GetLabels()[paasv1beta1.LabelEnvironmentID]
		if projectID == "" || obj.GetNamespace() != paasv1beta1.NamespaceName(environmentID) {
			t.Errorf("%T %s/%s: labels %v", obj, obj.GetNamespace(), obj.GetName(), obj.GetLabels())
		}
	}
	// The Application itself is deleted, not only swept away with the Namespace.
	if !slices.Contains(c.deleted, "Application "+app.Name) {
		t.Errorf("deleted = %v", c.deleted)
	}
	c.wantNothingLeft(t)
}

func TestEndToEnd_IsSkippedWithoutAProbeImage(t *testing.T) {
	c := newTenantCluster(t)

	check := status(t, c.run(context.Background(), quick).Checks, "end-to-end")

	if check.Status != preflight.StatusSkip || !strings.Contains(check.Detail, "--probe-image") {
		t.Errorf("end-to-end = %+v", check)
	}
	if len(c.builds) != 0 {
		t.Errorf("created %d Builds", len(c.builds))
	}
}

// The build-controller accepts only some images, so its reason is what tells the
// operator what to change. It is not worth waiting out.
func TestEndToEnd_SaysWhyTheBuildFailed(t *testing.T) {
	c := newTenantCluster(t)
	c.build = func(b *paasv1beta1.Build) {
		b.Status.Phase = paasv1beta1.BuildPhaseFailed
		b.Status.Conditions = []metav1.Condition{{Type: paasv1beta1.ConditionBuildSucceeded, Status: metav1.ConditionFalse,
			Reason: "ImageRegistryNotAllowed", Message: "the existing image's registry is not allowed",
			LastTransitionTime: metav1.Now()}}
	}

	check := endToEnd(t, c)

	wantEndToEndFailure(t, check, "ImageRegistryNotAllowed", "--probe-image")
	if strings.Contains(check.Detail, context.DeadlineExceeded.Error()) {
		t.Errorf("end-to-end waited out a Build that had failed: %s", check.Detail)
	}
	if len(c.applications) != 0 {
		t.Errorf("created an Application without an image")
	}
	c.wantNothingLeft(t)
}

func TestEndToEnd_AsksForTheBuildControllerWhenTheBuildIsNeverTaken(t *testing.T) {
	c := newTenantCluster(t)
	c.build = func(*paasv1beta1.Build) {}

	wantEndToEndFailure(t, endToEnd(t, c), "build-controller")
	c.wantNothingLeft(t)
}

func TestEndToEnd_SaysWhyTheApplicationIsNotReady(t *testing.T) {
	c := newTenantCluster(t)
	c.application = func(app *paasv1beta1.Application) {
		app.Status.Conditions = []metav1.Condition{{Type: paasv1beta1.ConditionReady, Status: metav1.ConditionFalse,
			Reason: "RollingOut", Message: "waiting", LastTransitionTime: metav1.Now()}}
	}
	c.applicationPod = &corev1.PodStatus{Phase: corev1.PodPending, ContainerStatuses: []corev1.ContainerStatus{{
		State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}}}}}

	wantEndToEndFailure(t, endToEnd(t, c), "RollingOut", "ImagePullBackOff")
	c.wantNothingLeft(t)
}

func TestEndToEnd_AsksForTheOrchestratorWhenTheApplicationIsNeverTaken(t *testing.T) {
	c := newTenantCluster(t)
	c.application = func(*paasv1beta1.Application) {}

	wantEndToEndFailure(t, endToEnd(t, c), "orchestrator")
	c.wantNothingLeft(t)
}

// Removing the Namespace would hide that deleting an Application alone does not
// stop it.
func TestEndToEnd_FailsWhenTheDeletedApplicationStillRuns(t *testing.T) {
	c := newTenantCluster(t)
	c.keepDeployment = true

	wantEndToEndFailure(t, endToEnd(t, c), "Deployment")
	c.wantNothingLeft(t)
}

func (c *tenantCluster) createBuild(ctx context.Context, w client.WithWatch, b *paasv1beta1.Build,
	opts ...client.CreateOption) error {
	c.builds = append(c.builds, b.DeepCopy())
	if err := w.Create(ctx, b, opts...); err != nil {
		return err
	}
	stored := b.DeepCopy()
	if c.build != nil {
		c.build(stored)
	} else {
		stored.Status.Phase = paasv1beta1.BuildPhaseSucceeded
		stored.Status.ImageRef = stored.Spec.Source.ExistingImage
	}
	return w.SubResource("status").Update(ctx, stored)
}

func (c *tenantCluster) createApplication(ctx context.Context, w client.WithWatch, app *paasv1beta1.Application,
	opts ...client.CreateOption) error {
	c.applications = append(c.applications, app.DeepCopy())
	if err := w.Create(ctx, app, opts...); err != nil {
		return err
	}
	deployment := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: app.Namespace, Name: app.Name}}
	if err := c.kube.Tracker().Add(deployment); err != nil {
		return err
	}
	if c.applicationPod != nil {
		pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: app.Namespace, Name: app.Name + "-1"},
			Status: *c.applicationPod}
		if err := c.kube.Tracker().Add(pod); err != nil {
			return err
		}
	}
	stored := app.DeepCopy()
	if c.application != nil {
		c.application(stored)
	} else {
		stored.Status.Conditions = []metav1.Condition{{Type: paasv1beta1.ConditionReady, Status: metav1.ConditionTrue,
			Reason: "RolloutSucceeded", LastTransitionTime: metav1.Now()}}
	}
	return w.SubResource("status").Update(ctx, stored)
}

// deleteApplication plays the garbage collector, which removes the Deployment
// the Application owns.
func (c *tenantCluster) deleteApplication(ctx context.Context, w client.WithWatch, app *paasv1beta1.Application,
	opts ...client.DeleteOption) error {
	c.deleted = append(c.deleted, "Application "+app.Name)
	if !c.keepDeployment {
		err := c.kube.Tracker().Delete(appsv1.SchemeGroupVersion.WithResource("deployments"), app.Namespace, app.Name)
		if err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return w.Delete(ctx, app, opts...)
}
