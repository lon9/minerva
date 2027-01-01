package orchestrator

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	reconcile "sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"
)

func reconcileAudited(t *testing.T, c client.Client, rec *auditlogtest.Recorder, env *paasv1beta1.Environment) error {
	t.Helper()
	r := &EnvironmentReconciler{Client: c, Config: validConfig(), Audit: rec}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Name: env.Name})
	return err
}

func eventsFor(rec *auditlogtest.Recorder, action string) []auditlog.Event {
	var out []auditlog.Event
	for _, e := range rec.Events {
		if e.Action == action {
			out = append(out, e)
		}
	}
	return out
}

func TestEnvironmentReconciler_recordsTheNamespaceAndIsolationPoliciesItCreates(t *testing.T) {
	// Arrange
	c := startEnvtest(t)
	rec := &auditlogtest.Recorder{}
	env := createEnv(t, c, "a1", "p1")

	// Act
	require.NoError(t, reconcileAudited(t, c, rec, env))

	// Assert
	ns := eventsFor(rec, "orchestrator.namespaces.create")
	require.Len(t, ns, 1)
	require.Equal(t, "env-a1", ns[0].ResourceID)
	require.Equal(t, "p1", ns[0].ProjectID)
	require.Equal(t, auditlog.ActorServiceAccount, ns[0].ActorType)
	require.Equal(t, "orchestrator", ns[0].ActorID)
	require.Equal(t, auditlog.OutcomeSuccess, ns[0].Outcome)
	require.NotEmpty(t, eventsFor(rec, "orchestrator.networkpolicy.create"), "NetworkPolicies are isolation, so their creation is audited")
	require.NotEmpty(t, eventsFor(rec, "orchestrator.rolebinding.create"), "RoleBindings grant access, so their creation is audited")
	for _, e := range rec.Events {
		require.NotContains(t, e.Action, "resourcequota", "quota and limit ranges are not in the audited set")
	}
}

func TestEnvironmentReconciler_recordsNothingWhenNothingChanged(t *testing.T) {
	// Arrange
	c := startEnvtest(t)
	env := createEnv(t, c, "a2", "p1")
	require.NoError(t, reconcileAudited(t, c, &auditlogtest.Recorder{}, env))
	rec := &auditlogtest.Recorder{}

	// Act
	require.NoError(t, reconcileAudited(t, c, rec, env))

	// Assert
	require.Empty(t, rec.Events, "a steady-state reconcile must not flood the trail")
}

func TestEnvironmentReconciler_recordsAPolicyItRepairsAfterManualEdit(t *testing.T) {
	// Arrange
	c := startEnvtest(t)
	ctx := context.Background()
	env := createEnv(t, c, "a3", "p1")
	require.NoError(t, reconcileAudited(t, c, &auditlogtest.Recorder{}, env))
	var policies networkingv1.NetworkPolicyList
	require.NoError(t, c.List(ctx, &policies, client.InNamespace("env-a3")))
	require.NotEmpty(t, policies.Items)
	edited := policies.Items[0]
	edited.Spec.PodSelector = metav1.LabelSelector{MatchLabels: map[string]string{"tampered": "yes"}}
	require.NoError(t, c.Update(ctx, &edited))
	rec := &auditlogtest.Recorder{}

	// Act
	require.NoError(t, reconcileAudited(t, c, rec, env))

	// Assert
	updates := eventsFor(rec, "orchestrator.networkpolicy.update")
	require.Len(t, updates, 1)
	require.Equal(t, edited.Name, updates[0].ResourceID)
	require.Equal(t, auditlog.OutcomeSuccess, updates[0].Outcome)
}

func TestEnvironmentReconciler_recordsTheNamespaceItDeletes(t *testing.T) {
	// Arrange
	c := startEnvtest(t)
	env := createEnv(t, c, "a4", "p1")
	require.NoError(t, reconcileAudited(t, c, &auditlogtest.Recorder{}, env))
	deleteEnv(t, c, "env-a4")
	rec := &auditlogtest.Recorder{}

	// Act
	require.NoError(t, reconcileAudited(t, c, rec, env))

	// Assert
	del := eventsFor(rec, "orchestrator.namespaces.delete")
	require.Len(t, del, 1)
	require.Equal(t, "env-a4", del[0].ResourceID)
	require.Equal(t, "p1", del[0].ProjectID)
	require.Equal(t, auditlog.OutcomeSuccess, del[0].Outcome)
}

func TestEnvironmentReconciler_recordsARefusedNamespaceAsDenied(t *testing.T) {
	// Arrange: the Namespace belongs to another project, so it is never adopted.
	c := startEnvtest(t)
	require.NoError(t, c.Create(context.Background(), &corev1.Namespace{
		Name: "env-a5", Labels: map[string]string{paasv1beta1.LabelProjectID: "someone-else"}}))
	rec := &auditlogtest.Recorder{}
	env := createEnv(t, c, "a5", "p1")

	// Act
	err := reconcileAudited(t, c, rec, env)

	// Assert
	require.Error(t, err)
	require.Len(t, rec.Events, 1)
	require.Equal(t, "orchestrator.namespaces.create", rec.Events[0].Action)
	require.Equal(t, auditlog.OutcomeDenied, rec.Events[0].Outcome)
	require.False(t, strings.Contains(rec.Events[0].Metadata, "someone-else"), "another project's id is not copied into this project's trail")
}
