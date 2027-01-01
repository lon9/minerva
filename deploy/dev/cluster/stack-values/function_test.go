package stackvalues

// Invariants of the Function release (function: function-admin and the trigger dispatcher;
// docs/todo/kind-stack-function-implementation-todo.md). Same role as pubsub_test.go: the
// cross-chart wiring that a rendering test cannot see.
//
// Knative Serving is not a chart. stack.sh runs deploy/cluster/knative/apply.sh from a hook
// before the first release that needs its CRDs.

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestFunctionReleaseIsListedInItsNamespace(t *testing.T) {
	r, _ := execRelease(t, "function")
	if r.chart != "function" || r.namespace != "function" {
		t.Errorf("function: chart %q namespace %q, want chart function namespace function", r.chart, r.namespace)
	}
}

func TestFunctionInstallOrder(t *testing.T) {
	pos := map[string]int{}
	for i, r := range loadReleases(t) {
		pos[r.name] = i
	}
	before := [][2]string{
		{"hydra", "function"},            // client credentials for audit
		{"iam-nodeagent", "function"},    // pkg/authz dials the node agent's socket first
		{"iam-admin", "function"},        // self-grants project.environments.reader
		{"project-admin", "function"},    // CreateFunction resolves the Project
		{"audit-writer", "function"},     // events
		{"workload-rbac", "function"},    // the ClusterRoles both processes are bound to
		{"paas-crds", "function"},        // Function / FunctionVersion
		{"build-controller", "function"}, // DeployFunction starts a Build
		{"orchestrator", "function"},     // realises a Function as a Knative Service
		{"pubsub-admin", "function"},     // the dispatcher fetches from PubSub
		{"traefik", "function"},          // its fninternal gateway Service
		{"function", "web-console"},
	}
	for _, p := range before {
		a, okA := pos[p[0]]
		b, okB := pos[p[1]]
		if !okA || !okB {
			t.Errorf("order %s -> %s: a release is missing from %s", p[0], p[1], manifestFile)
			continue
		}
		if a >= b {
			t.Errorf("%s must be installed before %s", p[0], p[1])
		}
	}
}

// Knative's CRDs must exist before the orchestrator starts watching Configurations and
// Revisions, so the hook that installs Knative belongs to a release at or before it.
func TestKnativeIsInstalledBeforeTheOrchestrator(t *testing.T) {
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	hook := regexp.MustCompile(`(?m)^(pre|post)_install_([a-z_]+)\(\) \{[^}]*knative/apply\.sh`).FindStringSubmatch(string(raw))
	if hook == nil {
		t.Fatal("stack.sh runs no deploy/cluster/knative/apply.sh from a pre/post_install hook, so nobody installs Knative Serving")
	}
	pos := map[string]int{}
	for i, r := range loadReleases(t) {
		pos[strings.ReplaceAll(r.name, "-", "_")] = i
	}
	h, ok := pos[hook[2]]
	if !ok {
		t.Fatalf("the Knative hook %s_install_%s names no release in %s", hook[1], hook[2], manifestFile)
	}
	orch := pos["orchestrator"]
	if h > orch || (h == orch && hook[1] == "post") {
		t.Errorf("Knative is installed by %s_install_%s, after the orchestrator (%d) has started", hook[1], hook[2], orch)
	}
}

// Each Hydra client is a Secret created by name in stack.sh and filled by bootstrap.sh; the
// dispatcher has its own trusted ServiceAccount.
func TestFunctionHydraClientsMatchTheBootstrapScript(t *testing.T) {
	r, v := execRelease(t, "function")
	bootstrap, err := os.ReadFile("../bootstrap.sh")
	if err != nil {
		t.Fatal(err)
	}
	for prefix, deployment := range map[string]string{"admin": "function-admin", "dispatcher": "function-trigger-dispatcher"} {
		name := lookup(v, prefix+".hydra.clientSecretRef.name")
		if name == "" {
			t.Errorf("%s.hydra.clientSecretRef.name is empty", prefix)
			continue
		}
		want := deployment + ":" + r.namespace + ":" + name
		if !strings.Contains(string(bootstrap), want) {
			t.Errorf("bootstrap.sh does not register %q, so %s would keep a placeholder secret", want, deployment)
		}
	}
}

// Single cluster: no kubeClusters.secretName makes function-admin use the in-cluster config as the
// "default" cluster. A kubeconfig Secret nobody creates would leave the Pod in ContainerCreating.
func TestFunctionUsesTheInClusterConfig(t *testing.T) {
	_, v := execRelease(t, "function")
	if l, _ := lookupAny(v, "kubeClusters.tokenClusterIDs").([]any); len(l) != 0 {
		t.Errorf("kubeClusters.tokenClusterIDs = %v, want empty on a single-cluster Kind", l)
	}
}

// DeployFunction is on only with a registry host, and an existing-image source may name only
// that registry; it must be the one the Build Service pushes to.
func TestFunctionRegistryHostMatchesTheBuildService(t *testing.T) {
	_, fv := execRelease(t, "function")
	_, bv := execRelease(t, "build-admin")
	got := lookup(fv, "admin.config.registryHost")
	if got == "" {
		t.Fatal("admin.config.registryHost is empty: DeployFunction would answer UNIMPLEMENTED")
	}
	if want := lookup(bv, "config.registryHost"); want != "" && got != want {
		t.Errorf("admin.config.registryHost = %q, build-admin pushes to %q", got, want)
	}
}

// The ClusterRoles function-admin and the dispatcher are bound to ship with workload-rbac,
// off by default.
func TestWorkloadRBACEnablesFunction(t *testing.T) {
	_, v := execRelease(t, "workload-rbac")
	for _, c := range []string{"function", "functionDispatcher"} {
		if on, _ := lookupAny(v, "components."+c).(bool); !on {
			t.Errorf("workload-rbac components.%s is not true: the service would be forbidden from the apiserver", c)
		}
	}
}

// Without knativeEnabled the orchestrator registers only the "function-unavailable"
// controller and no Function ever becomes Ready. The invoker image runs a Function's
// schedule CronJobs; unset, the schedules are silently not created. Found on the Kind stack.
func TestOrchestratorRunsFunctions(t *testing.T) {
	_, v := execRelease(t, "orchestrator")
	if on, _ := lookupAny(v, "config.knativeEnabled").(bool); !on {
		t.Error("orchestrator config.knativeEnabled is not true: the FunctionReconciler is not registered")
	}
	if got := lookup(v, "config.functionInvokerImage"); !strings.HasPrefix(got, "ghcr.io/minerva/function-invoker:") {
		t.Errorf("orchestrator config.functionInvokerImage = %q, want ghcr.io/minerva/function-invoker:<tag> (stack.sh builds and loads it)", got)
	}
}

// load_images builds and loads whatever first-party image a values file names; the invoker
// is named by an orchestrator config key, not a `repository:` line, so the script must look
// for that key too.
func TestStackLoadsTheFunctionInvokerImage(t *testing.T) {
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "functionInvokerImage") {
		t.Error("stack.sh load_images does not look for functionInvokerImage, so the invoker image is never built or loaded into the nodes")
	}
}

// Without its catalog in IAM's registry, `function` is missing from `project services
// available` and EnableService returns Internal (found on the Kind stack).
func TestFunctionBootstrapImportsItsCatalog(t *testing.T) {
	raw, err := os.ReadFile("../bootstrap.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`for svc in [a-z ]*\bfunction\b`).Match(raw) {
		t.Error("bootstrap.sh does not import the function permission catalog")
	}
}

// function-admin calls IAM and Project on Traefik's internal entryPoint (8001); a namespace
// missing from internalFrom times out there (found on the Kind stack: EnableService for
// `function` failed with Internal while granting project.environments.reader).
func TestFunctionNamespaceIsAdmittedByTraefikInternal(t *testing.T) {
	r, _ := execRelease(t, "function")
	_, v := execRelease(t, "traefik")
	list, _ := lookupAny(v, "networkPolicy.internalFrom").([]any)
	for _, e := range list {
		if strings.Contains(fmt.Sprint(e), "name:"+r.namespace+"]") {
			return
		}
	}
	t.Errorf("traefik networkPolicy.internalFrom does not admit the %s namespace", r.namespace)
}

// Without functionBuildpacks every Function source Build fails with SourceUnsupported
// (found on the Kind stack). The builder runs as uid/gid 33 (google-24), and like the other
// Build Pod images it is pre-pulled into the nodes by stack.sh.
func TestBuildControllerHasTheFunctionBuildpacksBuilder(t *testing.T) {
	_, v := execRelease(t, "build-controller")
	for key, want := range map[string]string{
		"config.functionBuildpacks.uid": "33",
		"config.functionBuildpacks.gid": "33",
	} {
		if got := fmt.Sprint(lookupAny(v, key)); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	image := lookup(v, "config.functionBuildpacks.image")
	if !strings.Contains(image, "@sha256:") {
		t.Errorf("config.functionBuildpacks.image = %q, want an image pinned by digest", image)
	}
	// Tag only: build-controller rejects a digest here (crane pulls it inside the Build Pod).
	if run := lookup(v, "config.functionBuildpacks.runImage"); run == "" || strings.Contains(run, "@") {
		t.Errorf("config.functionBuildpacks.runImage = %q, want a tag-only reference", run)
	}
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "functionBuildpacks") {
		t.Error("stack.sh load_build_images does not pre-pull the functionBuildpacks builder image")
	}
}

// The trigger dispatcher consumes Subscriptions straight from the Tenant NATS (client port), which
// admits only networkPolicy.clientFrom. Found on the Kind stack: every trigger stayed Pending with
// "connect to nats: dial tcp ...:4222: i/o timeout".
func TestTriggerDispatcherIsAdmittedByTheTenantNATS(t *testing.T) {
	r, _ := execRelease(t, "function")
	_, tv := execRelease(t, "nats-tenant")
	list, _ := lookupAny(tv, "networkPolicy.clientFrom").([]any)
	for _, e := range list {
		s := fmt.Sprint(e)
		if strings.Contains(s, r.namespace) && strings.Contains(s, "function-trigger-dispatcher") {
			return
		}
	}
	t.Errorf("nats-tenant networkPolicy.clientFrom does not admit app=function-trigger-dispatcher in namespace %s", r.namespace)
}

// workloadobs reads a Function's request rate, 5xx rate and latency from the queue-proxy Pods the
// knative-queue-proxy scrape job finds. Off, the job does not exist and those series are empty
// (found on the Kind stack, 2026-10-31).
func TestPrometheusScrapesTheFunctionQueueProxies(t *testing.T) {
	_, v := execRelease(t, "prometheus")
	if on, _ := lookupAny(v, "knativeFunctions.enabled").(bool); !on {
		t.Error("prometheus knativeFunctions.enabled is not true: a Function's request rate, error rate and latency are empty")
	}
}

// rules/function-revision-alerts.yml reads paas_crd_objects, which only the Orchestrator exports and
// only the orchestrator Pod scrape job collects. Off, the alerts silently never evaluate.
func TestPrometheusScrapesTheOrchestratorSoRevisionLeaksAreVisible(t *testing.T) {
	r, v := execRelease(t, "orchestrator")
	_, p := execRelease(t, "prometheus")
	if on, _ := lookupAny(p, "orchestrator.enabled").(bool); !on {
		t.Error("prometheus orchestrator.enabled is not true: paas_crd_objects is never scraped, so FunctionRevisionsLeaking cannot fire")
	}
	if got := lookup(p, "orchestrator.namespace"); got != "" && got != r.namespace {
		t.Errorf("prometheus orchestrator.namespace = %q, want the orchestrator release's namespace %q", got, r.namespace)
	}
	_ = v
}
