package workloadrbac

import (
	"slices"
	"testing"

	"github.com/lon9/minerva/services/orchestrator"
)

// Reading a Secret is granted per Environment Namespace, not cluster-wide (IMP-14): a controller
// whose ClusterRole could read Secrets anywhere could read kube-system's. The orchestrator binds
// env-secret-reader-<service> in each env Namespace; the chart only defines those roles.
func TestNoClusterRoleBindingGrantsSecretReadsClusterWide(t *testing.T) {
	// Arrange
	ms := loadAll(t)
	roles := map[string]manifest{}
	for _, m := range ms {
		if m.Kind == "ClusterRole" {
			roles[m.Metadata.Name] = m
		}
	}

	// Act / Assert
	for _, m := range ms {
		if m.Kind != "ClusterRoleBinding" {
			continue
		}
		for _, r := range roles[m.RoleRef.Name].Rules {
			if !has(r.APIGroups, "") || !has(r.Resources, "secrets") {
				continue
			}
			for _, verb := range []string{"get", "list", "watch"} {
				if has(r.Verbs, verb) {
					t.Errorf("ClusterRole %s (bound cluster-wide to %v) can %s Secrets in every Namespace", m.RoleRef.Name, m.Subjects, verb)
				}
			}
		}
	}
}

func TestEverySecretReaderServiceHasAReadRoleThatIsNeverBoundClusterWide(t *testing.T) {
	// Arrange
	ms := loadAll(t)
	wantVerbs := map[string][]string{
		"build-controller": {"get"},
		"config-admin":     {"list"},
		"database-admin":   {"get"},
		"kv-admin":         {"get"},
	}

	for _, service := range orchestrator.SecretReaderServices {
		role := orchestrator.SecretReaderRole(service)

		// Act
		rules := clusterRoleRules(ms, role)

		// Assert
		if len(rules) != 1 || !slices.Equal(rules[0].Resources, []string{"secrets"}) || len(rules[0].ResourceNames) != 0 {
			t.Errorf("%s rules = %+v, want a single rule on secrets", role, rules)
			continue
		}
		got := slices.Clone(rules[0].Verbs)
		slices.Sort(got)
		if !slices.Equal(got, wantVerbs[service]) {
			t.Errorf("%s verbs = %v, want %v", role, got, wantVerbs[service])
		}
		for _, m := range ms {
			if m.Kind == "ClusterRoleBinding" && m.RoleRef.Name == role {
				t.Errorf("%s is bound cluster-wide by %s; it must only be bound per Environment Namespace", role, m.Metadata.Name)
			}
		}
	}
}

// Without `bind` on exactly these roles the apiserver's escalation check rejects the
// orchestrator's RoleBinding (it does not hold secret read itself), and no Environment gets one.
func TestOrchestratorMayBindOnlyTheSecretReaderRoles(t *testing.T) {
	// Arrange
	rules := clusterRoleRules(loadAll(t), "orchestrator")
	var want []string
	for _, s := range orchestrator.SecretReaderServices {
		want = append(want, orchestrator.SecretReaderRole(s))
	}

	// Act
	var bindNames []string
	var manages bool
	for _, r := range rules {
		if slices.Contains(r.Resources, "clusterroles") && slices.Contains(r.Verbs, "bind") {
			if len(r.ResourceNames) == 0 {
				t.Errorf("bind on clusterroles must name the roles: %+v", r)
			}
			bindNames = append(bindNames, r.ResourceNames...)
		}
		if slices.Contains(r.Resources, "rolebindings") {
			manages = slices.Contains(r.Verbs, "create") && slices.Contains(r.Verbs, "update") &&
				slices.Contains(r.Verbs, "get") && slices.Contains(r.Verbs, "list") && slices.Contains(r.Verbs, "watch")
			if slices.Contains(r.Verbs, "delete") || slices.Contains(r.Verbs, "escalate") {
				t.Errorf("orchestrator must not delete RoleBindings or escalate: %+v", r)
			}
		}
	}

	// Assert
	slices.Sort(bindNames)
	slices.Sort(want)
	if !slices.Equal(bindNames, want) {
		t.Errorf("orchestrator may bind %v, want exactly %v", bindNames, want)
	}
	if !manages {
		t.Error("orchestrator cannot get/list/watch/create/update RoleBindings")
	}
}

// The orphan sweep lists Secrets one Environment Namespace at a time, so config-admin must be able to
// list the Environments that name those Namespaces.
func TestConfigAdminCanListEnvironmentsForTheOrphanSweep(t *testing.T) {
	got := grants(t, loadAll(t), "ClusterRole", "config-admin")
	requireGrants(t, got, "paas.dev/environments", "get", "list", "create")
}
