package workloadrbac

import (
	"bytes"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// grants returns "<apiGroup>/<resource>" -> verbs for the named ClusterRole or
// Role among ms, so a test can ask what a service may do to a resource.
func grants(t *testing.T, ms []manifest, kind, name string) map[string]map[string]bool {
	t.Helper()
	out := map[string]map[string]bool{}
	found := false
	for _, m := range ms {
		if m.Kind != kind || m.Metadata.Name != name {
			continue
		}
		found = true
		for _, r := range m.Rules {
			for _, g := range r.APIGroups {
				for _, res := range r.Resources {
					key := g + "/" + res
					if out[key] == nil {
						out[key] = map[string]bool{}
					}
					for _, v := range r.Verbs {
						out[key][v] = true
					}
				}
			}
		}
	}
	if !found {
		t.Fatalf("no %s/%s rendered", kind, name)
	}
	return out
}

func requireGrants(t *testing.T, got map[string]map[string]bool, resource string, verbs ...string) {
	t.Helper()
	for _, v := range verbs {
		if !got[resource][v] {
			t.Errorf("lacks %s on %s", v, resource)
		}
	}
}

// application-admin lists these kinds across all Namespaces for the orphan
// report (services/application/orphan_report.go); a missing list verb fails the
// whole report. It also lists Functions to return their quota on Environment
// deletion, and Databases to refuse deleting an Environment that still holds a
// protected one (EnvironmentDeleter), and Builds, Releases and FunctionVersions to tell
// Registry whether a running workload uses an image (ImageUsageFinder).
func TestApplicationAdminCanListEveryKindItReads(t *testing.T) {
	got := grants(t, loadAll(t), "ClusterRole", "application-admin")
	for _, r := range []string{"environments", "applications", "builds", "releases", "configrevisions", "jobs", "functions", "functionversions", "databases", "kvstores", "volumes", "workspaces", "customdomains"} {
		requireGrants(t, got, "paas.dev/"+r, "list")
	}
}

func TestDatabaseAdminCoversEveryKubeCallTheServiceMakes(t *testing.T) {
	got := grants(t, loadAll(t), "ClusterRole", "database-admin")
	for _, want := range []struct{ resource, verb string }{
		{"paas.dev/databases", "get"}, {"paas.dev/databases", "list"}, {"paas.dev/databases", "create"},
		{"paas.dev/databases", "update"}, {"paas.dev/databases", "delete"},
		// ProjectDatabaseDeleter marks each Database skip-tombstone with a merge Patch before deleting it.
		{"paas.dev/databases", "patch"},
		{"paas.dev/configrevisions", "list"},
		// Reading the CNPG Secrets is granted per Environment Namespace (env_secret_readers_test.go).
		{"/secrets", "update"},
		{"postgresql.cnpg.io/backups", "list"}, {"postgresql.cnpg.io/backups", "create"},
		{"postgresql.cnpg.io/clusters", "get"},
		{"storage.k8s.io/storageclasses", "get"}, {"storage.k8s.io/storageclasses", "list"},
		{"/configmaps", "list"},
	} {
		requireGrants(t, got, want.resource, want.verb)
	}
	if v := got["/secrets"]; v["create"] || v["delete"] || v["list"] || v["watch"] || v["get"] {
		t.Errorf("secrets verbs = %v; database-admin only rewrites the CNPG-created Secrets cluster-wide", v)
	}
}

func TestDatabaseAdminUsageRoleOnlyAllowsGetOnThePrometheusServiceProxy(t *testing.T) {
	for _, m := range loadAll(t) {
		if m.Kind != "Role" || m.Metadata.Name != "database-admin-usage" {
			continue
		}
		if len(m.Rules) != 1 {
			t.Fatalf("rules = %+v, want one", m.Rules)
		}
		r := m.Rules[0]
		if !slices.Equal(r.Resources, []string{"services/proxy"}) || !slices.Equal(r.ResourceNames, []string{"prometheus:9090"}) || !slices.Equal(r.Verbs, []string{"get"}) {
			t.Errorf("rule = %+v, want get on services/proxy prometheus:9090 only", r)
		}
		if m.Metadata.Namespace != "monitoring" {
			t.Errorf("namespace = %q, want monitoring", m.Metadata.Namespace)
		}
		return
	}
	t.Fatal("Role database-admin-usage not rendered")
}

func TestOrchestratorCoversWhatTheDatabaseReconcilerManages(t *testing.T) {
	got := grants(t, loadAll(t), "ClusterRole", "orchestrator")
	crud := []string{"get", "list", "watch", "create", "update", "delete"}
	requireGrants(t, got, "paas.dev/databases", "get", "list", "watch", "update")
	requireGrants(t, got, "paas.dev/databases/status", "get", "update")
	requireGrants(t, got, "paas.dev/databases/finalizers", "update")
	requireGrants(t, got, "postgresql.cnpg.io/clusters", crud...)
	requireGrants(t, got, "postgresql.cnpg.io/scheduledbackups", crud...)
	requireGrants(t, got, "postgresql.cnpg.io/databases", crud...)
	requireGrants(t, got, "barmancloud.cnpg.io/objectstores", crud...)
	requireGrants(t, got, "/persistentvolumeclaims", "list", "watch")
	// The VolumeReconciler reads the class to tell a claim that waits for a Pod from one being provisioned.
	requireGrants(t, got, "storage.k8s.io/storageclasses", "get")
	requireGrants(t, got, "/configmaps", "list", "create", "delete")
	if got["/secrets"] != nil {
		t.Error("the Orchestrator never reads tenant secret material; the backup credentials Secret is only referenced by name")
	}
}

// storage-controller reconciles Buckets only: informer + usage scan (get, list,
// watch), the finalizer (update), Status().Update, and the Lease its leader
// election holds. No patch or events (the manager has no event recorder).
// GetLimits reads the bucket-quota's used count; storage-admin otherwise only creates the quota (IMP-48).
// A fake client cannot catch the missing verb, so the rendered role is the check.
func TestStorageAdminMayReadButNotChangeResourceQuotas(t *testing.T) {
	// Arrange
	ms := render(t, "components.storage=true")

	// Act
	got := grants(t, ms, "ClusterRole", "storage-admin")

	// Assert
	requireGrants(t, got, "/resourcequotas", "create", "get")
	for _, denied := range []string{"update", "patch", "delete"} {
		if got["/resourcequotas"][denied] {
			t.Errorf("storage-admin must not %s resourcequotas: an operator's override has to survive", denied)
		}
	}
}

func TestStorageControllerIsLimitedToTheBucketsItReconciles(t *testing.T) {
	got := grants(t, loadAll(t), "ClusterRole", "storage-controller")
	want := map[string][]string{
		"paas.dev/buckets":           {"delete", "get", "list", "update", "watch"},
		"paas.dev/buckets/status":    {"update"},
		"paas.dev/storagecells":      {"get", "list", "watch"},
		"coordination.k8s.io/leases": {"create", "get", "list", "patch", "update", "watch"},
	}
	if len(got) != len(want) {
		t.Errorf("resources = %v, want exactly %v", got, want)
	}
	for resource, verbs := range want {
		var have []string
		for v := range got[resource] {
			have = append(have, v)
		}
		slices.Sort(have)
		if !slices.Equal(have, verbs) {
			t.Errorf("%s verbs = %v, want %v", resource, have, verbs)
		}
	}
}

// The dispatcher writes Function.status.triggers (the Orchestrator owns the
// rest of the status): get on functions and patch on the status subresource.
func TestFunctionDispatcherMayOnlyPatchTheFunctionStatus(t *testing.T) {
	got := grants(t, loadAll(t), "ClusterRole", "function-trigger-dispatcher")
	requireGrants(t, got, "paas.dev/functions/status", "patch")
	requireGrants(t, got, "paas.dev/functions", "get", "list", "watch")
	for resource, verbs := range got {
		for _, forbidden := range []string{"update", "create", "delete"} {
			if verbs[forbidden] {
				t.Errorf("%s allows %s", resource, forbidden)
			}
		}
		if strings.HasSuffix(resource, "/secrets") || strings.HasSuffix(resource, "/pods") {
			t.Errorf("dispatcher must not touch %s", resource)
		}
	}
}

func render(t *testing.T, sets ...string) []manifest {
	t.Helper()
	args := []string{"template", "workload-rbac", "."}
	for _, s := range sets {
		args = append(args, "--set", s)
	}
	cmd := exec.Command("helm", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\n%s", err, stderr.String())
	}
	var out []manifest
	dec := yaml.NewDecoder(&stdout)
	for {
		var m manifest
		if err := dec.Decode(&m); err != nil {
			break
		}
		if m.Kind != "" {
			out = append(out, m)
		}
	}
	return out
}

func kinds(ms []manifest, kind string) []string {
	var out []string
	for _, m := range ms {
		if m.Kind == kind {
			out = append(out, m.Metadata.Name)
		}
	}
	slices.Sort(out)
	return out
}

func TestOptionalComponentsAreOffByDefault(t *testing.T) {
	got := kinds(render(t), "ClusterRole")
	for _, optional := range []string{"database-admin", "kv-admin", "function-admin", "function-trigger-dispatcher"} {
		if slices.Contains(got, optional) {
			t.Errorf("%s must be off by default", optional)
		}
	}
	for _, core := range []string{"orchestrator", "application-admin", "build-controller", "storage-controller"} {
		if !slices.Contains(got, core) {
			t.Errorf("%s missing from the defaults", core)
		}
	}
}

// The admin services run where Traefik routes to them (routers.yml names
// <svc>.application / .build / .config / .release), as storage does.
func TestAdminServiceAccountsDefaultToTheTraefikRouteNamespaces(t *testing.T) {
	want := map[string]string{
		"application-admin": "application", "build-admin": "build", "build-controller": "build",
		"config-admin": "config", "release-admin": "release",
	}
	for _, m := range render(t) {
		if ns, ok := want[m.Metadata.Name]; ok && m.Kind == "ServiceAccount" && m.Metadata.Namespace != ns {
			t.Errorf("ServiceAccount %s namespace = %q, want %q", m.Metadata.Name, m.Metadata.Namespace, ns)
		}
	}
}

func TestServiceAccountsCanBeLeftToTheServiceCharts(t *testing.T) {
	if got := kinds(render(t, "serviceAccounts.create=false"), "ServiceAccount"); len(got) != 0 {
		t.Errorf("ServiceAccounts = %v, want none", got)
	}
	if got := kinds(render(t), "ServiceAccount"); !slices.Contains(got, "application-admin") {
		t.Errorf("ServiceAccounts = %v, want application-admin among them", got)
	}
}

func TestNamespacesFollowValues(t *testing.T) {
	ms := render(t, "namespace=ns-a", "storageNamespace=ns-s", "applicationNamespace=ns-app",
		"buildNamespace=ns-b", "configNamespace=ns-c", "releaseNamespace=ns-r", "routingNamespace=ns-rt")
	for _, m := range ms {
		if m.Kind != "ServiceAccount" {
			continue
		}
		want := "ns-a"
		switch {
		case strings.HasPrefix(m.Metadata.Name, "storage-"):
			want = "ns-s"
		case m.Metadata.Name == "application-admin":
			want = "ns-app"
		case strings.HasPrefix(m.Metadata.Name, "build-"):
			want = "ns-b"
		case m.Metadata.Name == "config-admin":
			want = "ns-c"
		case m.Metadata.Name == "release-admin":
			want = "ns-r"
		case strings.HasPrefix(m.Metadata.Name, "routing-"):
			want = "ns-rt"
		}
		if m.Metadata.Namespace != want {
			t.Errorf("ServiceAccount %s namespace = %q, want %q", m.Metadata.Name, m.Metadata.Namespace, want)
		}
	}
}

// The Role must name exactly the Services workloadobs-admin is configured to
// proxy to (WORKLOADOBS_ADMIN_{VICTORIALOGS,PROMETHEUS}_{SERVICE,PORT}).
func TestWorkloadobsFollowsTheConfiguredBackends(t *testing.T) {
	ms := render(t, "components.workloadobs=true",
		"workloadobs.victoriaLogs.service=vlogs", "workloadobs.victoriaLogs.port=8428")
	for _, m := range ms {
		if m.Kind == "Role" && m.Metadata.Name == "workloadobs-admin" {
			if got := m.Rules[0].ResourceNames; !slices.Equal(got, []string{"vlogs:8428", "prometheus:9090"}) {
				t.Errorf("resourceNames = %v, want the configured Service:port pair", got)
			}
			return
		}
	}
	t.Fatal("Role workloadobs-admin not rendered")
}

// build-admin resolves the GitCredential a git Build names (services/build: a
// github-app credential also supplies the URL), so it has to read it in the tenant
// Environment's Namespace. Found on the Kind stack: without it TriggerBuild answered Internal.
func TestBuildAdminCanReadTheGitCredentialsABuildNames(t *testing.T) {
	got := grants(t, loadAll(t), "ClusterRole", "build-admin")
	requireGrants(t, got, "paas.dev/gitcredentials", "get")
	if got["paas.dev/gitcredentials"]["list"] || got["paas.dev/gitcredentials"]["create"] {
		t.Error("build-admin must only get gitcredentials (it never lists or writes them)")
	}
}

// function-admin starts the Build of DeployFunction through services/build, which resolves
// the GitCredential the source names (a github-app credential also supplies the URL), so it
// has to read it in the tenant Environment's Namespace. Found on the Kind stack: deploying a
// Function from a private repository answered Internal.
func TestFunctionAdminCanReadTheGitCredentialsABuildNames(t *testing.T) {
	got := grants(t, loadAll(t), "ClusterRole", "function-admin")
	requireGrants(t, got, "paas.dev/gitcredentials", "get")
	if got["paas.dev/gitcredentials"]["list"] || got["paas.dev/gitcredentials"]["create"] {
		t.Error("function-admin must only get gitcredentials (it never lists or writes them)")
	}
}

// config-admin validates every database_refs entry by Getting the Database CRD
// in the revision's Namespace (services/config requireDatabases). Without the
// grant, `configs create --database-ref` fails with an internal error (IMP-31).
// Read-only: config-admin must never be able to change a Database.
func TestConfigAdminCanReadDatabasesButNotWriteThem(t *testing.T) {
	got := grants(t, loadAll(t), "ClusterRole", "config-admin")
	requireGrants(t, got, "paas.dev/databases", "get")
	for _, v := range []string{"create", "update", "patch", "delete"} {
		if got["paas.dev/databases"][v] {
			t.Errorf("config-admin must not %s databases", v)
		}
	}
}

// config-admin validates every kv_refs entry by Getting the KVStore CRD in the revision's
// Namespace (services/config requireKVStores). Read-only: it must never change a KVStore.
func TestConfigAdminCanReadKVStoresButNotWriteThem(t *testing.T) {
	got := grants(t, loadAll(t), "ClusterRole", "config-admin")
	requireGrants(t, got, "paas.dev/kvstores", "get")
	for _, v := range []string{"list", "create", "update", "patch", "delete"} {
		if got["paas.dev/kvstores"][v] {
			t.Errorf("config-admin must not %s kvstores", v)
		}
	}
}

// CancelBuild marks a Build with the paas.dev/cancel-requested annotation (the spec is
// immutable), so build-admin has to patch Builds. Found on the Kind stack: without it
// `builds cancel` answered Internal. It must not get update or delete.
func TestBuildAdminCanPatchBuildsToCancelThem(t *testing.T) {
	got := grants(t, loadAll(t), "ClusterRole", "build-admin")
	requireGrants(t, got, "paas.dev/builds", "get", "list", "create", "patch")
	if got["paas.dev/builds"]["update"] || got["paas.dev/builds"]["delete"] {
		t.Error("build-admin must only patch builds, never update or delete them")
	}
}

// FollowBuildLogs (ADR-0138) reads the Build's Pod and follows its log, so build-admin has to get
// pods and pods/log. Read-only and without list/watch: it only ever names the one Pod a Build owns.
func TestBuildAdminCanReadOneBuildPodAndItsLogButNothingMore(t *testing.T) {
	got := grants(t, loadAll(t), "ClusterRole", "build-admin")
	requireGrants(t, got, "/pods", "get")
	requireGrants(t, got, "/pods/log", "get")
	for _, res := range []string{"/pods", "/pods/log"} {
		for _, v := range []string{"list", "watch", "create", "update", "patch", "delete"} {
			if got[res][v] {
				t.Errorf("build-admin must not %s %s", v, res)
			}
		}
	}
}
