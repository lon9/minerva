// Package orchestratortest holds helpers for tests that drive the Orchestrator's reconcilers
// against an envtest apiserver.
package orchestratortest

import (
	"context"
	"testing"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// InstallIsolationPolicies creates the policies the Orchestrator requires before it readies an
// Environment (IMP-13), in the shape the workload-rbac chart installs them. The policies here only
// have to exist and deny: each validates a resource nothing else touches, and always passes, so they
// never interfere with the test. The real rules are tested against the chart's own templates.
// names is orchestrator.IsolationPolicies (passed in so this package stays importable from the
// orchestrator package's own tests).
func InstallIsolationPolicies(t *testing.T, c client.Client, names []string) {
	t.Helper()
	ctx := context.Background()
	for _, name := range names {
		policy := &admissionregistrationv1.ValidatingAdmissionPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec: admissionregistrationv1.ValidatingAdmissionPolicySpec{
				FailurePolicy: ptr(admissionregistrationv1.Fail),
				MatchConstraints: &admissionregistrationv1.MatchResources{
					ResourceRules: []admissionregistrationv1.NamedRuleWithOperations{{
						RuleWithOperations: admissionregistrationv1.RuleWithOperations{
							Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create},
							Rule: admissionregistrationv1.Rule{
								APIGroups: []string{"orchestratortest.paas.dev"}, APIVersions: []string{"v1"}, Resources: []string{"never"},
							},
						},
					}},
				},
				Validations: []admissionregistrationv1.Validation{{Expression: "true"}},
			},
		}
		binding := &admissionregistrationv1.ValidatingAdmissionPolicyBinding{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec: admissionregistrationv1.ValidatingAdmissionPolicyBindingSpec{
				PolicyName:        name,
				ValidationActions: []admissionregistrationv1.ValidationAction{admissionregistrationv1.Deny},
			},
		}
		if err := c.Create(ctx, policy); err != nil {
			t.Fatalf("create ValidatingAdmissionPolicy %s: %v", name, err)
		}
		if err := c.Create(ctx, binding); err != nil {
			t.Fatalf("create ValidatingAdmissionPolicyBinding %s: %v", name, err)
		}
	}
}

func ptr[T any](v T) *T { return &v }
