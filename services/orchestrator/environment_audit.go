package orchestrator

import (
	"context"
	"encoding/json"
	"strings"

	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
)

// Audit names for what the Orchestrator does to a tenant Namespace on its own
// (DES-10, ADR-0048 Decision 11): no user caused these, so the actor is the
// Orchestrator's own service account. Recording is best-effort: the Orchestrator
// holds CRDs only, so there is no Outbox to make it transactional.
const (
	// auditActorOrchestrator is the system actor of every event below.
	auditActorOrchestrator = "orchestrator"

	auditActionNamespaceCreate = "orchestrator.namespaces.create"
	auditActionNamespaceDelete = "orchestrator.namespaces.delete"

	auditResourceNamespace = "namespace"

	// The reason on a refused or failed operation: a closed set, never the text of
	// an error, which can carry another project's identifiers.
	auditReasonNamespaceConflict = "namespace_belongs_to_another_project"
	auditReasonFailed            = "failed"
)

// recordSystemEvent records one Orchestrator operation on a tenant Namespace
// object. A nil Audit records nothing, so zero-value reconcilers behave as before.
func (r *EnvironmentReconciler) recordSystemEvent(ctx context.Context, env *paasv1beta1.Environment, action, resourceType, resourceID string, outcome auditlog.Outcome, reason string) {
	if r.Audit == nil {
		return
	}
	r.Audit.Record(ctx, auditlog.Event{
		ProjectID:    env.Spec.ProjectID,
		ActorType:    auditlog.ActorServiceAccount,
		ActorID:      auditActorOrchestrator,
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Outcome:      outcome,
		Metadata:     systemEventMetadata(env.Spec.EnvironmentID, reason),
	})
}

func systemEventMetadata(environmentID, reason string) string {
	b, err := json.Marshal(struct {
		EnvironmentID string `json:"environment_id"`
		Reason        string `json:"reason,omitempty"`
	}{EnvironmentID: environmentID, Reason: reason})
	if err != nil {
		return ""
	}
	return string(b)
}

// auditedKind names the isolation and access objects whose changes are audited
// (RoleBindings and NetworkPolicies, including Cilium's). ResourceQuota and
// LimitRange are sizing, not isolation, and are left out.
func auditedKind(obj client.Object) (string, bool) {
	switch o := obj.(type) {
	case *networkingv1.NetworkPolicy:
		return "networkpolicy", true
	case *rbacv1.RoleBinding:
		return "rolebinding", true
	case *unstructured.Unstructured:
		return strings.ToLower(o.GetKind()), true
	default:
		return "", false
	}
}

// recordUpsert records a created or repaired object. An unchanged one is not
// recorded: every reconcile visits every object, so that would flood the trail.
func (r *EnvironmentReconciler) recordUpsert(ctx context.Context, env *paasv1beta1.Environment, obj client.Object, result controllerutil.OperationResult, upsertErr error) {
	kind, ok := auditedKind(obj)
	if !ok {
		return
	}
	switch {
	case upsertErr != nil:
		r.recordSystemEvent(ctx, env, "orchestrator."+kind+".apply", kind, obj.GetName(), auditlog.OutcomeError, auditReasonFailed)
	case result == controllerutil.OperationResultCreated:
		r.recordSystemEvent(ctx, env, "orchestrator."+kind+".create", kind, obj.GetName(), auditlog.OutcomeSuccess, "")
	case result == controllerutil.OperationResultUpdated:
		r.recordSystemEvent(ctx, env, "orchestrator."+kind+".update", kind, obj.GetName(), auditlog.OutcomeSuccess, "")
	}
}
