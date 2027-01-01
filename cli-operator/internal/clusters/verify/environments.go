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
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// LabelVerifyRun marks what a run of verify creates, with the run's ID. A check
// removes what carries its run's ID when it ends, and what an interrupted run
// left, whatever its ID, is removed at the start of the next one. Two runs
// against one cluster at a time are therefore not supported.
const LabelVerifyRun = "paas.dev/verify-run"

// testRun is what the checks of one run of verify create under.
type testRun struct {
	id string
	// err is why what an earlier run left is still there. No check creates
	// anything then.
	err error
}

// startTestRun removes what earlier runs left. It touches the cluster only when
// a check may create something in it.
func startTestRun(ctx context.Context, target *Target, opts Options) testRun {
	run := testRun{id: uuid.NewString()}
	if opts.ProbeImage != "" && target != nil {
		if err := removeTestResources(ctx, *target, opts, LabelVerifyRun); err != nil {
			run.err = fmt.Errorf("remove what an earlier run left: %w", err)
		}
	}
	return run
}

// remove deletes what the run made. It also runs after a failure or a
// cancellation: what is left behind would stay until the next verify.
func (r testRun) remove(ctx context.Context, target Target, opts Options) error {
	if err := removeTestResources(context.WithoutCancel(ctx), target, opts, LabelVerifyRun+"="+r.id); err != nil {
		return fmt.Errorf("clean up: %w", err)
	}
	return nil
}

// testEnvironment is an Environment of no Project, made so that the cluster's
// orchestrator gives the checks a Namespace as it would give a tenant.
type testEnvironment struct {
	environment *paasv1beta1.Environment
}

func (e testEnvironment) namespace() string {
	return paasv1beta1.NamespaceName(e.environment.Spec.EnvironmentID)
}

func newTestEnvironment(runID string) testEnvironment {
	// The IDs are UUIDs like the Platform's: they reach label values, audit
	// events and object names.
	id := uuid.NewString()
	env := &paasv1beta1.Environment{Spec: paasv1beta1.EnvironmentSpec{ProjectID: uuid.NewString(), EnvironmentID: id}}
	env.Name = paasv1beta1.NamespaceName(id)
	env.Labels = map[string]string{LabelVerifyRun: runID}
	return testEnvironment{environment: env}
}

// waitReady waits until the orchestrator has made the Namespace with its
// policies.
func waitReady(ctx context.Context, target Target, opts Options, env testEnvironment) error {
	bounded, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	return WaitFor(bounded, opts.Interval, func(ctx context.Context) error {
		var current paasv1beta1.Environment
		if err := target.Resources.Get(ctx, client.ObjectKeyFromObject(env.environment), &current); err != nil {
			return fmt.Errorf("get the Environment %s: %w", env.environment.Name, err)
		}
		condition := apimeta.FindStatusCondition(current.Status.Conditions, paasv1beta1.ConditionNamespaceReady)
		switch {
		case condition == nil:
			return fmt.Errorf("the Environment %s has no %s condition: is the orchestrator running?",
				current.Name, paasv1beta1.ConditionNamespaceReady)
		case condition.Status != metav1.ConditionTrue:
			return fmt.Errorf("the Environment %s is not %s: %s: %s",
				current.Name, paasv1beta1.ConditionNamespaceReady, condition.Reason, condition.Message)
		}
		return nil
	})
}

// removeTestResources deletes the Environments, and the Namespaces made
// without one, that selector matches, and waits until they and the Namespaces of
// those Environments are gone, which takes the Pods with them.
func removeTestResources(ctx context.Context, target Target, opts Options, selector string) error {
	bounded, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	parsed, err := labels.Parse(selector)
	if err != nil {
		return fmt.Errorf("the selector %q: %w", selector, err)
	}
	var environments paasv1beta1.EnvironmentList
	if err := target.Resources.List(bounded, &environments, client.MatchingLabelsSelector{Selector: parsed}); err != nil {
		return fmt.Errorf("list the test Environments: %w", err)
	}
	namespaces, err := target.Kube.CoreV1().Namespaces().List(bounded, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return fmt.Errorf("list the test namespaces: %w", err)
	}
	var problems []error
	var left []string
	for i := range environments.Items {
		env := &environments.Items[i]
		if err := target.Resources.Delete(bounded, env); client.IgnoreNotFound(err) != nil {
			problems = append(problems, fmt.Errorf("delete the test Environment %s: %w", env.Name, err))
		}
		left = append(left, paasv1beta1.NamespaceName(env.Spec.EnvironmentID))
	}
	for _, namespace := range namespaces.Items {
		err := target.Kube.CoreV1().Namespaces().Delete(bounded, namespace.Name, metav1.DeleteOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			problems = append(problems, fmt.Errorf("delete the test namespace %s: %w", namespace.Name, err))
		}
		left = append(left, namespace.Name)
	}
	if err := errors.Join(problems...); err != nil {
		return err
	}
	if len(left) == 0 {
		return nil
	}
	return WaitFor(bounded, opts.Interval, func(ctx context.Context) error {
		return gone(ctx, target, environments.Items, left)
	})
}

func gone(ctx context.Context, target Target, environments []paasv1beta1.Environment, namespaces []string) error {
	var left []string
	for _, env := range environments {
		var current paasv1beta1.Environment
		err := target.Resources.Get(ctx, client.ObjectKey{Name: env.Name}, &current)
		switch {
		case err == nil:
			left = append(left, "Environment "+env.Name)
		case !apierrors.IsNotFound(err):
			return fmt.Errorf("get the Environment %s: %w", env.Name, err)
		}
	}
	for _, namespace := range namespaces {
		_, err := target.Kube.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
		switch {
		case err == nil:
			left = append(left, "namespace "+namespace)
		case !apierrors.IsNotFound(err):
			return fmt.Errorf("get the namespace %s: %w", namespace, err)
		}
	}
	if len(left) > 0 {
		return fmt.Errorf("still there: %s", strings.Join(left, ", "))
	}
	return nil
}
