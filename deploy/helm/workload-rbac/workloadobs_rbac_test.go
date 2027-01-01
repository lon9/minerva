package workloadrbac

import (
	"slices"
	"testing"
)

// workloadobs-admin reads a workload cluster's VictoriaLogs and Prometheus
// through the apiserver's service proxy (ADR-0099). Its credential in each
// cluster must reach exactly those two Services and nothing else: the proxy is
// an arbitrary-HTTP path to anything the ServiceAccount may proxy to, so a
// wider rule would turn a bug in the fixed-query templates into cluster access.

func workloadobsManifests(ms []manifest) (roles, bindings []manifest) {
	for _, m := range ms {
		switch {
		case m.Kind == "Role" && m.Metadata.Name == "workloadobs-admin":
			roles = append(roles, m)
		case m.Kind == "RoleBinding" && m.Metadata.Name == "workloadobs-admin":
			bindings = append(bindings, m)
		}
	}
	return roles, bindings
}

func TestWorkloadobsAdmin_mayOnlyGetTheServiceProxyOfTheTwoBackends(t *testing.T) {
	// Arrange
	roles, _ := workloadobsManifests(loadAll(t))

	// Assert
	if len(roles) != 1 {
		t.Fatalf("want exactly one Role workloadobs-admin, got %d", len(roles))
	}
	if len(roles[0].Rules) != 1 {
		t.Fatalf("want exactly one rule, got %+v", roles[0].Rules)
	}
	r := roles[0].Rules[0]
	if !slices.Equal(r.APIGroups, []string{""}) || !slices.Equal(r.Resources, []string{"services/proxy"}) {
		t.Errorf("rule must be on core services/proxy only, got groups %v resources %v", r.APIGroups, r.Resources)
	}
	if !slices.Equal(r.Verbs, []string{"get"}) {
		t.Errorf("verbs = %v, want only get (every backend call is a GET)", r.Verbs)
	}
	if !slices.Equal(slices.Sorted(slices.Values(r.ResourceNames)), []string{"prometheus:9090", "victorialogs:9428"}) {
		t.Errorf("resourceNames = %v, want exactly the two backends", r.ResourceNames)
	}
}

func TestWorkloadobsAdmin_roleLivesInTheBackendNamespaceAndIsNeverClusterWide(t *testing.T) {
	// Arrange
	ms := loadAll(t)
	roles, bindings := workloadobsManifests(ms)

	// Assert
	if len(roles) != 1 || roles[0].Metadata.Namespace != "monitoring" {
		t.Fatalf("Role must be in the monitoring namespace the backends run in, got %+v", roles)
	}
	if len(bindings) != 1 || bindings[0].Metadata.Namespace != "monitoring" || bindings[0].RoleRef.Kind != "Role" {
		t.Fatalf("want one RoleBinding to the Role in monitoring, got %+v", bindings)
	}
	for _, m := range ms {
		if (m.Kind == "ClusterRole" || m.Kind == "ClusterRoleBinding") && m.Metadata.Name == "workloadobs-admin" {
			t.Errorf("workloadobs-admin must not have a %s: its access is namespaced", m.Kind)
		}
	}
	for _, m := range ms {
		if m.Kind != "ClusterRoleBinding" {
			continue
		}
		for _, s := range m.Subjects {
			if s.Name == "workloadobs-admin" {
				t.Errorf("ClusterRoleBinding %q grants workloadobs-admin cluster-wide access", m.Metadata.Name)
			}
		}
	}
}

// Traefik's routers.yml sends workloadobs-admin traffic to
// workloadobs-admin.workloadobs.svc, so the ServiceAccount the RoleBinding names
// must be the one in that namespace. A subject in the orchestrator's namespace
// would bind a ServiceAccount that does not exist and leave every log and metric
// query forbidden.
func TestWorkloadobsAdmin_bindingNamesTheServiceAccountInItsOwnNamespace(t *testing.T) {
	// Arrange
	_, bindings := workloadobsManifests(loadAll(t))

	// Assert
	if len(bindings) != 1 || len(bindings[0].Subjects) != 1 {
		t.Fatalf("want one RoleBinding with one subject, got %+v", bindings)
	}
	if s := bindings[0].Subjects[0]; s.Name != "workloadobs-admin" || s.Namespace != "workloadobs" {
		t.Errorf("subject = %s/%s, want workloadobs/workloadobs-admin", s.Namespace, s.Name)
	}
}
