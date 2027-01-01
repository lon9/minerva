package workloadrbac

import "testing"

// Both Routing processes run in the Namespace Traefik's routers.yml dials (routing.svc),
// not in the platform namespace; a binding that names the wrong namespace grants nothing
// and only shows up as a Forbidden at the first reconcile.
func TestRoutingBindingsNameTheServiceAccountsInTheRoutingNamespace(t *testing.T) {
	// Arrange / Act
	ms := loadAll(t)

	// Assert
	seen := map[string]bool{}
	for _, m := range ms {
		isBinding := m.Kind == "ClusterRoleBinding" || m.Kind == "RoleBinding"
		if !isBinding || (m.Metadata.Name != "routing-admin" && m.Metadata.Name != "routing-controller") {
			continue
		}
		seen[m.Metadata.Name] = true
		if len(m.Subjects) != 1 || m.Subjects[0].Name != m.Metadata.Name || m.Subjects[0].Namespace != "routing" {
			t.Errorf("%s %s subjects = %+v, want routing/%s", m.Kind, m.Metadata.Name, m.Subjects, m.Metadata.Name)
		}
	}
	if len(seen) != 2 {
		t.Errorf("found bindings for %v, want routing-admin and routing-controller", seen)
	}
	for _, m := range ms {
		isRoutingSA := m.Kind == "ServiceAccount" && (m.Metadata.Name == "routing-admin" || m.Metadata.Name == "routing-controller")
		if isRoutingSA && m.Metadata.Namespace != "routing" {
			t.Errorf("ServiceAccount %s namespace = %q, want routing", m.Metadata.Name, m.Metadata.Namespace)
		}
	}
}

func TestRoutingNamespaceFollowsValues(t *testing.T) {
	// Arrange / Act
	ms := render(t, "components.routing=true", "routingNamespace=ns-routing")

	// Assert
	for _, m := range ms {
		isRoutingSA := m.Kind == "ServiceAccount" && (m.Metadata.Name == "routing-admin" || m.Metadata.Name == "routing-controller")
		if isRoutingSA && m.Metadata.Namespace != "ns-routing" {
			t.Errorf("ServiceAccount %s namespace = %q, want ns-routing", m.Metadata.Name, m.Metadata.Namespace)
		}
	}
}
