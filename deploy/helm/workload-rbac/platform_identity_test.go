package workloadrbac

import (
	"strings"
	"testing"
)

// platformServices are the Platform services that call a workload cluster's apiserver
// (the ones kubeClusters lists); the controllers run inside the cluster and stay ServiceAccounts.
var platformServices = []string{
	"application-admin", "application-webhook", "build-admin", "release-admin", "config-admin",
	"workloadobs-admin", "database-admin", "kv-admin", "workspace-admin", "routing-admin", "function-admin",
}

func TestPlatformServicesAreUsersWhenTheApiserverTrustsThePlatformIssuer(t *testing.T) {
	// Arrange
	ms := render(t, "platformIdentity.mode=oidcUser", "components.database=true", "components.kv=true",
		"components.function=true", "components.workloadobs=true", "components.workspace=true")

	// Act
	users := map[string]bool{}
	for _, m := range ms {
		if m.Kind != "RoleBinding" && m.Kind != "ClusterRoleBinding" {
			continue
		}
		for _, s := range m.Subjects {
			if s.Kind == "User" {
				users[s.Name] = true
			}
			if s.Kind == "ServiceAccount" && contains(platformServices, s.Name) {
				t.Errorf("%s %s still binds the ServiceAccount %s", m.Kind, m.Metadata.Name, s.Name)
			}
		}
	}

	// Assert
	for _, svc := range platformServices {
		found := false
		for u := range users {
			if strings.HasPrefix(u, "platform:system:serviceaccount:") && strings.HasSuffix(u, ":"+svc) {
				found = true
			}
		}
		if !found {
			t.Errorf("no User subject for %s in %v", svc, users)
		}
	}
}

func TestControllersStayServiceAccountsInOidcUserMode(t *testing.T) {
	ms := render(t, "platformIdentity.mode=oidcUser", "components.functionDispatcher=true")
	want := map[string]bool{"orchestrator": false, "build-controller": false, "routing-controller": false, "function-trigger-dispatcher": false}
	for _, m := range ms {
		for _, s := range m.Subjects {
			if _, ok := want[s.Name]; ok && s.Kind == "ServiceAccount" {
				want[s.Name] = true
			}
		}
	}
	for name, ok := range want {
		if !ok {
			t.Errorf("%s is not bound as a ServiceAccount", name)
		}
	}
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
