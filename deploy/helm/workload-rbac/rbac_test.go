// Least-privilege checks over the objects the workload-rbac chart renders with
// every component on (ADR-0082): each
// service may only write its own CRD kinds, Secret writes belong to
// config-admin, and workload objects (Deployment etc.) belong to orchestrator.
package workloadrbac

import (
	"slices"
	"testing"
)

type rule struct {
	APIGroups     []string `yaml:"apiGroups"`
	Resources     []string `yaml:"resources"`
	ResourceNames []string `yaml:"resourceNames"`
	Verbs         []string `yaml:"verbs"`
}

type manifest struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Rules   []rule `yaml:"rules"`
	RoleRef struct {
		Kind string `yaml:"kind"`
		Name string `yaml:"name"`
	} `yaml:"roleRef"`
	Subjects []struct {
		Kind      string `yaml:"kind"`
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"subjects"`
}

var writeVerbs = []string{"create", "update", "patch", "delete", "deletecollection", "*"}

// loadAll renders the chart with every component on, the widest grant it can make.
func loadAll(t *testing.T) []manifest {
	t.Helper()
	return render(t, "components.database=true", "components.kv=true", "components.function=true",
		"components.functionDispatcher=true", "components.workloadobs=true", "components.workspace=true")
}

func writes(r rule) bool {
	for _, v := range r.Verbs {
		if slices.Contains(writeVerbs, v) {
			return true
		}
	}
	return false
}

func has(list []string, want string) bool {
	return slices.Contains(list, want) || slices.Contains(list, "*")
}

// clusterWideWriters returns, per ClusterRole bound through a ClusterRoleBinding,
// the subjects that can write the given resource in every namespace.
func clusterWideWriters(ms []manifest, group, resource string) []string {
	roles := map[string]manifest{}
	for _, m := range ms {
		if m.Kind == "ClusterRole" {
			roles[m.Metadata.Name] = m
		}
	}
	var out []string
	for _, m := range ms {
		if m.Kind != "ClusterRoleBinding" {
			continue
		}
		role, ok := roles[m.RoleRef.Name]
		if !ok {
			continue
		}
		for _, r := range role.Rules {
			if has(r.APIGroups, group) && has(r.Resources, resource) && writes(r) {
				for _, s := range m.Subjects {
					out = append(out, s.Name)
				}
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// build-controller also creates/deletes the short-lived per-Build push and git
// credential Secrets (ADR-0069/0084; get/create/delete only, never list), which
// is why it is the one allowed exception to "config values live in config-admin".
// database-admin reads and rewrites the CNPG-created <id>-app / <id>-ca Secrets
// (credentials read and rotation, ADR-0117); the ids are generated per Database so
// resourceNames cannot confine it, and the code touches only those two.
// application-admin only creates (never reads, updates or deletes) the Secret of a
// GitCredential in the Environment's Namespace (ADR-0121); the Secret is owned by the
// GitCredential CRD and garbage collected with it. Namespaces are not known in advance,
// so resourceNames cannot confine it.
// routing-controller has no Secret access (ADR-0105: cleanup is garbage collection);
// TestRoutingControllerHasNoSecretOrDeleteAccess pins that.
func TestClusterWideSecretWritesAreLimitedToKnownWriters(t *testing.T) {
	// Arrange
	ms := loadAll(t)

	// Act
	got := clusterWideWriters(ms, "", "secrets")

	// Assert
	if want := []string{"application-admin", "build-controller", "config-admin", "database-admin", "kv-admin"}; !slices.Equal(got, want) {
		t.Fatalf("cluster-wide Secret writers = %v, want %v", got, want)
	}
}

// Secret reads (get, list, watch) are bound per Environment Namespace, never cluster-wide:
// TestNoClusterRoleBindingGrantsSecretReadsClusterWide (env_secret_readers_test.go).

func TestWorkloadObjectWritesBelongToOrchestratorOnly(t *testing.T) {
	ms := loadAll(t)
	for _, c := range []struct{ group, resource string }{
		{"apps", "deployments"},
		{"autoscaling", "horizontalpodautoscalers"},
		{"traefik.io", "ingressroutes"},
		{"flagger.app", "canaries"},
		{"", "serviceaccounts"},
		{"", "namespaces"},
	} {
		got := clusterWideWriters(ms, c.group, c.resource)
		// storage-admin may create the storage Namespace only (ADR-0072), checked below.
		if c.resource == "namespaces" {
			got = slices.DeleteFunc(got, func(s string) bool { return s == "storage-admin" })
		}
		// routing-controller owns the per-domain IngressRoutes (ADR-0105); the
		// Orchestrator keeps the default-hostname ones.
		if c.resource == "ingressroutes" {
			got = slices.DeleteFunc(got, func(s string) bool { return s == "routing-controller" })
		}
		if !slices.Equal(got, []string{"orchestrator"}) {
			t.Errorf("%s/%s writers = %v, want [orchestrator]", c.group, c.resource, got)
		}
	}
}

func TestReleaseAdminWritesOnlyWhatItNeeds(t *testing.T) {
	ms := loadAll(t)
	for _, want := range []struct{ group, resource string }{
		{"paas.dev", "releases"}, {"paas.dev", "releases/status"}, {"paas.dev", "applications"}, {"paas.dev", "builds"}, {"paas.dev", "builds/status"},
	} {
		if !slices.Contains(clusterWideWriters(ms, want.group, want.resource), "release-admin") {
			t.Errorf("release-admin must be able to write %s/%s", want.group, want.resource)
		}
	}
	for _, denied := range []struct{ group, resource string }{
		{"", "secrets"}, {"apps", "deployments"}, {"paas.dev", "configrevisions"}, {"paas.dev", "environments"},
	} {
		if slices.Contains(clusterWideWriters(ms, denied.group, denied.resource), "release-admin") {
			t.Errorf("release-admin must not write %s/%s", denied.group, denied.resource)
		}
	}
}

func TestConfigAdminOnlyWritesConfigRevisionsAndSecrets(t *testing.T) {
	ms := loadAll(t)
	if !slices.Contains(clusterWideWriters(ms, "paas.dev", "configrevisions"), "config-admin") {
		t.Error("config-admin must be able to write configrevisions")
	}
	for _, denied := range []struct{ group, resource string }{
		{"paas.dev", "releases"}, {"paas.dev", "applications"}, {"paas.dev", "builds"}, {"apps", "deployments"},
	} {
		if slices.Contains(clusterWideWriters(ms, denied.group, denied.resource), "config-admin") {
			t.Errorf("config-admin must not write %s/%s", denied.group, denied.resource)
		}
	}
}

func TestEveryServiceAccountIsBound(t *testing.T) {
	ms := loadAll(t)
	bound := map[string]bool{}
	for _, m := range ms {
		if m.Kind == "ClusterRoleBinding" || m.Kind == "RoleBinding" {
			for _, s := range m.Subjects {
				bound[s.Name] = true
			}
		}
	}
	for _, m := range ms {
		if m.Kind == "ServiceAccount" && !bound[m.Metadata.Name] {
			t.Errorf("ServiceAccount %s has no binding", m.Metadata.Name)
		}
	}
}

func TestRoutingControllerHasNoSecretAndOnlyIngressRouteDeleteAccess(t *testing.T) {
	ms := loadAll(t)
	for _, m := range ms {
		if m.Kind != "ClusterRole" || m.Metadata.Name != "routing-controller" {
			continue
		}
		for _, r := range m.Rules {
			if has(r.APIGroups, "") && has(r.Resources, "secrets") {
				t.Errorf("routing-controller must not access Secrets (rule %v): it never sees key material", r.Resources)
			}
			if has(r.Verbs, "deletecollection") {
				t.Errorf("routing-controller must not deletecollection %v", r.Resources)
			}
			// The one allowed delete is withdrawing an IngressRoute whose target stopped
			// publishing (ADR-0112 3.); all other cleanup is the garbage collector's.
			if has(r.Verbs, "delete") && (!has(r.APIGroups, "traefik.io") || len(r.Resources) != 1 || r.Resources[0] != "ingressroutes") {
				t.Errorf("routing-controller must not delete %v: cleanup is the garbage collector's", r.Resources)
			}
		}
		return
	}
	t.Fatal("ClusterRole routing-controller not found")
}

func TestRoutingWritersAreLimitedToTheirOwnKinds(t *testing.T) {
	ms := loadAll(t)
	for _, c := range []struct {
		group, resource string
		want            []string
	}{
		{"paas.dev", "customdomains", []string{"routing-admin", "routing-controller"}},
		{"paas.dev", "customdomains/status", []string{"routing-controller"}},
		{"cert-manager.io", "certificates", []string{"routing-controller"}},
	} {
		if got := clusterWideWriters(ms, c.group, c.resource); !slices.Equal(got, c.want) {
			t.Errorf("%s/%s writers = %v, want %v", c.group, c.resource, got, c.want)
		}
	}
	for _, denied := range []struct{ group, resource string }{
		{"paas.dev", "applications"}, {"paas.dev", "applications/status"}, {"apps", "deployments"},
	} {
		for _, who := range []string{"routing-admin", "routing-controller"} {
			if slices.Contains(clusterWideWriters(ms, denied.group, denied.resource), who) {
				t.Errorf("%s must not write %s/%s", who, denied.group, denied.resource)
			}
		}
	}
}

// Deleting an Environment makes application-admin delete the webhook Secret of each of its
// Applications. That Secret lives in the platform namespace, not the Environment's, so the
// cluster-wide create-only rule does not cover it.
func TestApplicationAdminCanDeleteItsWebhookSecretsInThePlatformNamespace(t *testing.T) {
	// Arrange
	ms := loadAll(t)
	roles := map[string]manifest{}
	for _, m := range ms {
		if m.Kind == "Role" {
			roles[m.Metadata.Namespace+"/"+m.Metadata.Name] = m
		}
	}

	// Act
	var deletes bool
	for _, m := range ms {
		if m.Kind != "RoleBinding" || m.Metadata.Namespace != "paas-system" {
			continue
		}
		bound := false
		for _, s := range m.Subjects {
			bound = bound || (s.Name == "application-admin" && s.Namespace == "application")
		}
		if !bound {
			continue
		}
		for _, r := range roles[m.Metadata.Namespace+"/"+m.RoleRef.Name].Rules {
			deletes = deletes || (has(r.APIGroups, "") && has(r.Resources, "secrets") && has(r.Verbs, "delete"))
		}
	}

	// Assert
	if !deletes {
		t.Error("application-admin cannot delete Secrets in paas-system; Environment deletion fails with Internal")
	}
}

// A Build whose Pod creation was refused (tenant quota) leaves its git credential copy behind,
// and a GitHub App token is minted anew on the next attempt, so the copy is rewritten
// (services/build/git_credentials.go). Without update that Build never starts.
func TestBuildControllerCanRefreshItsGitCredentialSecret(t *testing.T) {
	// Arrange
	ms := loadAll(t)

	// Act
	var verbs []string
	for _, m := range ms {
		if m.Kind != "ClusterRole" || m.Metadata.Name != "build-controller" {
			continue
		}
		for _, r := range m.Rules {
			if has(r.APIGroups, "") && has(r.Resources, "secrets") {
				verbs = append(verbs, r.Verbs...)
			}
		}
	}
	slices.Sort(verbs)

	// Assert
	if want := []string{"create", "delete", "update"}; !slices.Equal(verbs, want) {
		t.Errorf("build-controller cluster-wide secrets verbs = %v, want %v", verbs, want)
	}
}

// The push credential Secret is created after the Build's Pod started, and build-controller
// patches the Pod so the kubelet mounts it at once (services/build/push_credentials.go). The
// confine-controller-writes policy limits that update to annotations.
func TestBuildControllerMayPatchButNotReplaceItsPods(t *testing.T) {
	// Arrange
	ms := loadAll(t)

	// Act
	var verbs []string
	for _, m := range ms {
		if m.Kind != "ClusterRole" || m.Metadata.Name != "build-controller" {
			continue
		}
		for _, r := range m.Rules {
			if has(r.APIGroups, "") && has(r.Resources, "pods") {
				verbs = append(verbs, r.Verbs...)
			}
		}
	}
	slices.Sort(verbs)

	// Assert
	if want := []string{"create", "delete", "get", "list", "patch", "watch"}; !slices.Equal(verbs, want) {
		t.Errorf("build-controller pods verbs = %v, want %v", verbs, want)
	}
}
