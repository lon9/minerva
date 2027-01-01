package verify

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
)

// testWorkloadName is the test Application's name, and the repository its Build
// would push to, which a Build of an existing image does not.
const testWorkloadName = "cluster-verify"

// checkEndToEnd runs a worker Application in a test Environment, the way a
// tenant's runs in the cluster, and deletes it. The objects are written to the
// cluster directly: nothing goes through the public API. target is nil unless
// composition.cluster passed.
func checkEndToEnd(ctx context.Context, target *Target, opts Options, run testRun) preflight.Check {
	check := preflight.Check{Name: "end-to-end", Status: preflight.StatusFail}
	switch {
	case opts.ProbeImage == "":
		check.Status = preflight.StatusSkip
		check.Detail = "not checked: pass --probe-image to run a test Application in the cluster"
		return check
	case target == nil:
		check.Detail = "not checked: composition.cluster failed"
		return check
	}
	if err := runTestApplication(ctx, *target, opts, run); err != nil {
		check.Detail = strings.ReplaceAll(err.Error(), "\n", "; ")
		return check
	}
	check.Status = preflight.StatusPass
	check.Detail = "a Build of the existing image succeeds, and its worker Application becomes ready in a test Environment and is deleted"
	return check
}

func runTestApplication(ctx context.Context, target Target, opts Options, run testRun) (err error) {
	if run.err != nil {
		return run.err
	}
	// The Build, the Release and the Application go with the Environment's
	// Namespace.
	defer func() { err = errors.Join(err, run.remove(ctx, target, opts)) }()

	env := newTestEnvironment(run.id)
	if err := target.Resources.Create(ctx, env.environment); err != nil {
		return fmt.Errorf("create the test Environment %s: %w", env.environment.Name, err)
	}
	if err := waitReady(ctx, target, opts, env); err != nil {
		return err
	}
	build, release, app := testWorkload(env, opts.ProbeImage)
	if err := target.Resources.Create(ctx, build); err != nil {
		return fmt.Errorf("create the test Build: %w", err)
	}
	if err := waitForImage(ctx, target, opts, build); err != nil {
		return err
	}
	// The Release first: the Application names it.
	if err := target.Resources.Create(ctx, release); err != nil {
		return fmt.Errorf("create the test Release: %w", err)
	}
	if err := target.Resources.Create(ctx, app); err != nil {
		return fmt.Errorf("create the test Application: %w", err)
	}
	if err := waitForApplication(ctx, target, opts, app); err != nil {
		return err
	}
	return deleteApplication(ctx, target, opts, app)
}

// testWorkload is a worker, which has no hostname, route or authentication: the
// entry point is not part of this check. Its objects are named and labelled the
// way the Platform's services write a tenant's.
func testWorkload(env testEnvironment, image string) (*paasv1beta1.Build, *paasv1beta1.Release, *paasv1beta1.Application) {
	appID, releaseID, buildID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	meta := func(name string) metav1.ObjectMeta {
		return metav1.ObjectMeta{Namespace: env.namespace(), Name: name, Labels: map[string]string{
			paasv1beta1.LabelProjectID:     env.environment.Spec.ProjectID,
			paasv1beta1.LabelEnvironmentID: env.environment.Spec.EnvironmentID,
			paasv1beta1.LabelApplicationID: appID,
		}}
	}
	build := &paasv1beta1.Build{ObjectMeta: meta(buildID), Spec: paasv1beta1.BuildSpec{
		ApplicationRef: appID,
		Destination:    paasv1beta1.BuildDestination{Repository: testWorkloadName},
		Source:         paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: image},
	}}
	release := &paasv1beta1.Release{ObjectMeta: meta(releaseID), Spec: paasv1beta1.ReleaseSpec{
		ApplicationRef:  appID,
		BuildRef:        buildID,
		Container:       paasv1beta1.ContainerSpec{Args: []string{"serve"}},
		RolloutStrategy: paasv1beta1.RolloutStrategy{Type: paasv1beta1.RolloutRollingUpdate},
	}}
	app := &paasv1beta1.Application{ObjectMeta: meta(appID), Spec: paasv1beta1.ApplicationSpec{
		DisplayName:      testWorkloadName,
		Name:             testWorkloadName,
		Kind:             paasv1beta1.ApplicationKindWorker,
		ActiveReleaseRef: releaseID,
	}}
	return build, release, app
}

// waitForImage waits for the build-controller to record the image.
func waitForImage(ctx context.Context, target Target, opts Options, build *paasv1beta1.Build) error {
	bounded, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	var failed error
	err := WaitFor(bounded, opts.Interval, func(ctx context.Context) error {
		var current paasv1beta1.Build
		if err := target.Resources.Get(ctx, client.ObjectKeyFromObject(build), &current); err != nil {
			return fmt.Errorf("get the test Build: %w", err)
		}
		switch current.Status.Phase {
		case paasv1beta1.BuildPhaseSucceeded:
			if current.Status.ImageRef == "" {
				return errors.New("the test Build succeeded without an image")
			}
			return nil
		case paasv1beta1.BuildPhaseFailed, paasv1beta1.BuildPhaseCancelled:
			// It stays as it is: waiting would only delay the reason.
			failed = fmt.Errorf("the test Build is %s: %s (--probe-image must be in a registry the build-controller "+
				"allows, and be either pinned by digest or readable without credentials)", current.Status.Phase,
				conditionDetail(current.Status.Conditions, paasv1beta1.ConditionBuildSucceeded))
			return nil
		case "":
			return errors.New("the test Build has no phase: is the build-controller running?")
		}
		return fmt.Errorf("the test Build is %s", current.Status.Phase)
	})
	return errors.Join(err, failed)
}

// waitForApplication waits for the orchestrator to run the Release.
func waitForApplication(ctx context.Context, target Target, opts Options, app *paasv1beta1.Application) error {
	bounded, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	var failed error
	var pods string
	err := WaitFor(bounded, opts.Interval, func(ctx context.Context) error {
		var current paasv1beta1.Application
		if err := target.Resources.Get(ctx, client.ObjectKeyFromObject(app), &current); err != nil {
			return fmt.Errorf("get the test Application: %w", err)
		}
		if apimeta.IsStatusConditionTrue(current.Status.Conditions, paasv1beta1.ConditionReady) {
			return nil
		}
		// Read before the Namespace is removed, and kept for a wait that ends
		// during a later try.
		if seen := podsOf(ctx, target, app.Namespace); seen != "" {
			pods = seen
		}
		if apimeta.IsStatusConditionTrue(current.Status.Conditions, paasv1beta1.ConditionDegraded) {
			failed = fmt.Errorf("the test Application is degraded: %s",
				conditionDetail(current.Status.Conditions, paasv1beta1.ConditionDegraded))
			return nil
		}
		if apimeta.FindStatusCondition(current.Status.Conditions, paasv1beta1.ConditionReady) == nil {
			return fmt.Errorf("the test Application has no %s condition: is the orchestrator running?",
				paasv1beta1.ConditionReady)
		}
		return fmt.Errorf("the test Application is not ready: %s",
			conditionDetail(current.Status.Conditions, paasv1beta1.ConditionReady))
	})
	if err = errors.Join(err, failed); err != nil && pods != "" {
		return fmt.Errorf("%w; %s", err, pods)
	}
	return err
}

func conditionDetail(conditions []metav1.Condition, conditionType string) string {
	condition := apimeta.FindStatusCondition(conditions, conditionType)
	if condition == nil {
		return "no " + conditionType + " condition"
	}
	return strings.TrimSuffix(condition.Reason+": "+condition.Message, ": ")
}

// podsOf says what state the Pods of a Namespace are in, which is where a
// failed image pull shows. It returns "" when it cannot tell.
func podsOf(ctx context.Context, target Target, namespace string) string {
	pods, err := target.Kube.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return ""
	}
	states := make([]string, 0, len(pods.Items))
	for i := range pods.Items {
		states = append(states, "Pod "+pods.Items[i].Name+" is "+podState(&pods.Items[i]))
	}
	return strings.Join(states, ", ")
}

// deleteApplication sees that deleting the Application alone stops it, before
// the Namespace goes and takes everything with it.
func deleteApplication(ctx context.Context, target Target, opts Options, app *paasv1beta1.Application) error {
	bounded, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	if err := target.Resources.Delete(bounded, app); err != nil {
		return fmt.Errorf("delete the test Application: %w", err)
	}
	return WaitFor(bounded, opts.Interval, func(ctx context.Context) error {
		var current paasv1beta1.Application
		err := target.Resources.Get(ctx, client.ObjectKeyFromObject(app), &current)
		if err == nil {
			return errors.New("the deleted test Application is still there")
		}
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("get the test Application: %w", err)
		}
		_, err = target.Kube.AppsV1().Deployments(app.Namespace).Get(ctx, app.Name, metav1.GetOptions{})
		switch {
		case err == nil:
			return fmt.Errorf("the Deployment %s/%s of the deleted Application is still there", app.Namespace, app.Name)
		case !apierrors.IsNotFound(err):
			return fmt.Errorf("get the Deployment %s/%s: %w", app.Namespace, app.Name, err)
		}
		return nil
	})
}
