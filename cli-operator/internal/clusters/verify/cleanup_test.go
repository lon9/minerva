package verify_test

import (
	"context"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/clusters/verify"
)

func (c *tenantCluster) namespaces(t *testing.T) []string {
	t.Helper()
	list, err := c.kube.CoreV1().Namespaces().List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, n := range list.Items {
		names = append(names, n.Name)
	}
	slices.Sort(names)
	return names
}

func markedNamespace(name, run string) *corev1.Namespace {
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{verify.LabelVerifyRun: run}}}
}

// A check that makes a Namespace of its own leaves it behind when interrupted,
// with no Environment that would take it along.
func TestRun_RemovesTheNamespacesAnEarlierRunLeft(t *testing.T) {
	c := newTenantCluster(t)
	for _, namespace := range []*corev1.Namespace{
		markedNamespace("verify-old", "old"),
		{ObjectMeta: metav1.ObjectMeta{Name: "tenant"}},
	} {
		if err := c.kube.Tracker().Add(namespace); err != nil {
			t.Fatal(err)
		}
	}

	check := isolation(t, c.run(context.Background(), withImage))

	if check.Status != preflight.StatusPass {
		t.Errorf("isolation = %+v", check)
	}
	if got := c.namespaces(t); !slices.Equal(got, []string{"tenant"}) {
		t.Errorf("namespaces = %v", got)
	}
}

// What a check removes when it ends is what carries its run's ID, so that one
// check cannot take away what another made.
func TestIsolation_RemovesOnlyItsOwnRunWhenItEnds(t *testing.T) {
	c := newTenantCluster(t)
	made := false
	c.onClient = func() {
		if made {
			return
		}
		made = true
		if err := c.kube.Tracker().Add(markedNamespace("verify-another", "another")); err != nil {
			t.Error(err)
		}
		err := c.resources.Create(context.Background(), &paasv1beta1.Environment{
			ObjectMeta: metav1.ObjectMeta{Name: "env-another", Labels: map[string]string{verify.LabelVerifyRun: "another"}},
			Spec:       paasv1beta1.EnvironmentSpec{ProjectID: "p", EnvironmentID: "another"},
		})
		if err != nil {
			t.Error(err)
		}
	}
	check := isolation(t, c.run(context.Background(), withImage))

	if check.Status != preflight.StatusPass {
		t.Errorf("isolation = %+v", check)
	}
	if got := c.environments(t); !slices.Equal(got, []string{"env-another"}) {
		t.Errorf("environments = %v", got)
	}
	if got := c.namespaces(t); !slices.Equal(got, []string{paasv1beta1.NamespaceName("another"), "verify-another"}) {
		t.Errorf("namespaces = %v", got)
	}
}

func TestIsolation_CreatesNothingWhenAnEarlierRunCannotBeRemoved(t *testing.T) {
	c := newTenantCluster(t, &paasv1beta1.Environment{
		ObjectMeta: metav1.ObjectMeta{Name: "env-old", Labels: map[string]string{verify.LabelVerifyRun: "old"}},
		Spec:       paasv1beta1.EnvironmentSpec{ProjectID: "p-old", EnvironmentID: "old"},
	})
	c.stuck = true
	if err := c.kube.Tracker().Add(&corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: paasv1beta1.NamespaceName("old")}}); err != nil {
		t.Fatal(err)
	}

	wantFailure(t, isolation(t, c.run(context.Background(), withImage)), "remove what an earlier run left")
	c.wantNothingCreated(t)
}
