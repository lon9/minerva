package workloadrbac

import "testing"

// function-admin and the trigger dispatcher run in the function Namespace (Traefik's
// routers.yml dials function-admin.function.svc), so the ServiceAccounts and the
// subjects of their bindings must follow functionNamespace. Found on the Kind stack:
// bindings naming paas-system left the dispatcher forbidden from listing Functions.
func TestFunctionServiceAccountsAndBindingsFollowFunctionNamespace(t *testing.T) {
	ms := render(t, "components.function=true", "components.functionDispatcher=true",
		"functionNamespace=ns-f", "namespace=ns-a")
	seen := map[string]bool{}
	for _, m := range ms {
		switch m.Kind {
		case "ServiceAccount":
			if m.Metadata.Name != "function-admin" && m.Metadata.Name != "function-trigger-dispatcher" {
				continue
			}
			seen["sa/"+m.Metadata.Name] = true
			if m.Metadata.Namespace != "ns-f" {
				t.Errorf("ServiceAccount %s namespace = %q, want ns-f", m.Metadata.Name, m.Metadata.Namespace)
			}
		case "ClusterRoleBinding":
			if m.Metadata.Name != "function-admin" && m.Metadata.Name != "function-trigger-dispatcher" {
				continue
			}
			seen["crb/"+m.Metadata.Name] = true
			if len(m.Subjects) != 1 || m.Subjects[0].Name != m.Metadata.Name || m.Subjects[0].Namespace != "ns-f" {
				t.Errorf("ClusterRoleBinding %s subjects = %+v, want ns-f/%s", m.Metadata.Name, m.Subjects, m.Metadata.Name)
			}
		}
	}
	for _, k := range []string{"sa/function-admin", "sa/function-trigger-dispatcher", "crb/function-admin", "crb/function-trigger-dispatcher"} {
		if !seen[k] {
			t.Errorf("%s was not rendered", k)
		}
	}
}

// function-admin ensures the Environment CRD of the Environment a Function is created in
// (pkg/envensure: Get, then Create when absent), like config-admin and database-admin.
// Found on the Kind stack: without this rule CreateFunction failed with Internal.
func TestFunctionAdminMayGetAndCreateEnvironments(t *testing.T) {
	// Arrange / Act
	got := grants(t, loadAll(t), "ClusterRole", "function-admin")

	// Assert
	requireGrants(t, got, "paas.dev/environments", "get", "create")
}

// pkg/hostalloc lists Applications (slug and hostname-label uniqueness across Applications and
// Functions) when a Function is created. Found on the Kind stack: get-only made CreateFunction
// fail with Internal.
func TestFunctionAdminMayListApplications(t *testing.T) {
	// Arrange / Act
	got := grants(t, loadAll(t), "ClusterRole", "function-admin")

	// Assert
	requireGrants(t, got, "paas.dev/applications", "get", "list")
}

// The Orchestrator's crdmetrics exposes Knative Revisions per Function through a metadata
// informer, which lists and watches them; without watch it logs "forbidden" forever.
func TestOrchestratorMayListWatchAndDeleteKnativeRevisions(t *testing.T) {
	// Arrange
	got := grants(t, loadAll(t), "ClusterRole", "orchestrator")

	// Act / Assert
	requireGrants(t, got, "serving.knative.dev/revisions", "list", "watch", "delete")
}

// The Environment reconciler applies the L7 egress policy that confines an
// Environment to its own Functions on the internal entryPoint (DES-04).
func TestOrchestratorMayApplyTheFunctionGatewayCiliumPolicy(t *testing.T) {
	// Arrange
	got := grants(t, loadAll(t), "ClusterRole", "orchestrator")

	// Act / Assert
	requireGrants(t, got, "cilium.io/ciliumnetworkpolicies", "get", "list", "watch", "create", "update")
}
