package stackvalues

// Invariants of the execution-platform releases (Environment / Application /
// Config / Build / Release, docs/todo/kind-stack-exec-platform-implementation-todo.md).
// They are written before the releases exist (Phase 0, RED): each test fails
// until Phase 1/2 add the release rows and values files, and then keeps the
// cross-chart wiring from drifting the way the core stack's did.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// execNamespaces is the namespace plan decided in Phase 0. The control-plane
// admin services run where Traefik's routers.yml sends them (<svc>.application,
// .build, .config, .release; registry-admin in registry), the orchestrator and
// the webhook in paas-system with workload-rbac (their ServiceAccounts and
// Secret-reading Roles live there); Prometheus and Flagger sit where the
// Flagger chart's default URLs and MetricTemplates expect them.
var execNamespaces = map[string]string{
	"paas-crds":           "paas-system",
	"prometheus":          "monitoring",
	"flagger":             "flagger-system",
	"zot":                 "registry",
	"registry-admin":      "registry",
	"config-admin":        "config",
	"application-admin":   "application",
	"application-webhook": "paas-system",
	"orchestrator":        "paas-system",
	"release-admin":       "release",
	"build-admin":         "build",
	"build-controller":    "build",
	"workload-auth":       "paas-system",
}

// execRelease returns the release and its values, failing when the stack does
// not install it (yet).
func execRelease(t *testing.T, name string) (release, map[string]any) {
	t.Helper()
	for _, r := range loadReleases(t) {
		if r.name == name {
			return r, loadValues(t, r)
		}
	}
	t.Fatalf("%s is not in %s (execution platform)", name, manifestFile)
	return release{}, nil
}

func TestExecReleasesAreListedInTheirNamespace(t *testing.T) {
	have := map[string]release{}
	for _, r := range loadReleases(t) {
		have[r.name] = r
	}
	for name, ns := range execNamespaces {
		r, ok := have[name]
		if !ok {
			t.Errorf("%s is not in %s", name, manifestFile)
			continue
		}
		if r.chart != name {
			t.Errorf("%s uses chart %s, want %s", name, r.chart, name)
		}
		if r.namespace != ns {
			t.Errorf("%s namespace = %q, want %q", name, r.namespace, ns)
		}
	}
}

// Dependencies of the execution platform. TestInstallOrder skips a pair whose
// release is not listed; this one does not, so a missing release is an error.
func TestExecInstallOrder(t *testing.T) {
	pos := map[string]int{}
	for i, r := range loadReleases(t) {
		pos[r.name] = i
	}
	before := [][2]string{
		{"paas-crds", "traefik"},     // CRDs before anything that creates their CRs
		{"traefik", "prometheus"},    // Prometheus scrapes Traefik's metrics Service
		{"prometheus", "flagger"},    // Flagger's MetricTemplates point at it
		{"flagger", "orchestrator"},  // flaggerEnabled
		{"flagger", "release-admin"}, // Canary Releases need Flagger's CRD
		{"storage-admin", "zot"},     // zot's sidecar mints STS credentials (ADR-0092)
		{"zot", "registry-admin"},
		{"project-admin", "config-admin"},
		{"config-admin", "application-admin"},
		{"application-admin", "application-webhook"},
		{"workload-rbac", "orchestrator"},
		{"workload-auth", "orchestrator"}, // IAM-mode Applications publish through its ForwardAuth (ADR-0122)
		{"orchestrator", "release-admin"},
		{"registry-admin", "build-admin"},
		{"build-admin", "build-controller"},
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

var provisionedIfAbsent = regexp.MustCompile(`(?m)^\s*ensure_secret_if_absent\s+(\S+)\s+(\S+)`)

// (a) A Hydra client is created by bootstrap.sh, after the chart is installed:
// until then stack.sh must hold a placeholder, created only when absent so a
// re-run never overwrites the real secret.
func TestExecHydraClientSecretsStartAsPlaceholders(t *testing.T) {
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	placeholders := map[string]bool{}
	for _, m := range provisionedIfAbsent.FindAllStringSubmatch(string(raw), -1) {
		placeholders[m[1]+"/"+m[2]] = true
	}
	// zot's credentials sidecar reads a copy of registry-admin's client, not a
	// placeholder of its own, so zot is not listed here.
	for _, name := range []string{
		"config-admin", "application-admin", "release-admin",
		"build-admin", "build-controller", "registry-admin",
	} {
		r, v := execRelease(t, name)
		found := false
		walk("", v, func(_ string, node any) {
			m, ok := node.(map[string]any)
			if !ok {
				return
			}
			ref, ok := m["clientSecretRef"].(map[string]any)
			if !ok {
				return
			}
			secret, _ := ref["name"].(string)
			if secret == "" {
				return
			}
			found = true
			if !placeholders[r.namespace+"/"+secret] {
				t.Errorf("%s: hydra client Secret %s/%s must be created by ensure_secret_if_absent", name, r.namespace, secret)
			}
		})
		if !found {
			t.Errorf("%s has no hydra clientSecretRef", name)
		}
	}
}

// (b) The registry host, the apps domain and the gateway origin are written in
// several charts; a mismatch only shows up when a Build pushes or a Release is
// reached.
func TestExecEndpointsAgreeAcrossCharts(t *testing.T) {
	_, orch := execRelease(t, "orchestrator")
	_, app := execRelease(t, "application-admin")
	_, buildAdmin := execRelease(t, "build-admin")
	_, buildCtl := execRelease(t, "build-controller")

	domain := lookup(orch, "config.appsBaseDomain")
	if domain == "" || strings.Contains(domain, "://") || strings.Contains(domain, "*") {
		t.Errorf("orchestrator config.appsBaseDomain = %q, want a bare DNS name", domain)
	}
	if got := lookup(app, "config.appsBaseDomain"); got != domain {
		t.Errorf("application-admin config.appsBaseDomain = %q, want orchestrator's %q", got, domain)
	}

	registry := lookup(buildAdmin, "config.registryHost")
	if registry == "" || strings.Contains(registry, "://") {
		t.Errorf("build-admin config.registryHost = %q, want host[:port]", registry)
	}
	if got := lookup(buildCtl, "config.registryHost"); got != registry {
		t.Errorf("build-controller config.registryHost = %q, want build-admin's %q", got, registry)
	}

	// Tenant Pods call the API through it: scheme and host only (the chart appends paths).
	gw := lookup(orch, "config.gatewayURL")
	if !regexp.MustCompile(`^https?://[^/]+$`).MatchString(gw) {
		t.Errorf("orchestrator config.gatewayURL = %q, want scheme+host with no path", gw)
	}
	if lookup(orch, "config.workloadIdentityAudience") == "" {
		t.Error("orchestrator config.workloadIdentityAudience is empty")
	}
}

// (c) kubeClusters either names a Secret that stack.sh creates, or is empty and
// the in-cluster config serves the single "default" cluster. Every service that
// reaches workload clusters must be configured the same way.
func TestExecKubeClustersAreConsistent(t *testing.T) {
	have := provisionedObjects(t)
	type clusters struct{ secret, ids string }
	var first *clusters
	for _, name := range []string{
		"application-admin", "application-webhook", "build-admin",
		"release-admin", "config-admin",
	} {
		r, v := execRelease(t, name)
		kc, _ := v["kubeClusters"].(map[string]any)
		ids, _ := kc["tokenClusterIDs"].([]any)
		secret, _ := kc["secretName"].(string)
		switch {
		case secret == "" && len(ids) > 0:
			t.Errorf("%s: kubeClusters.tokenClusterIDs without secretName", name)
		case secret != "" && len(ids) == 0:
			t.Errorf("%s: kubeClusters.secretName without tokenClusterIDs", name)
		case secret != "" && !have[r.namespace+"/"+secret]:
			t.Errorf("%s references %s/%s, but stack.sh does not create it", name, r.namespace, secret)
		}
		keys := make([]string, 0, len(ids))
		for _, id := range ids {
			keys = append(keys, fmt.Sprint(id))
		}
		sort.Strings(keys)
		cur := clusters{secret, strings.Join(keys, ",")}
		if first == nil {
			first = &cur
		} else if cur != *first {
			t.Errorf("%s kubeClusters = %+v, differs from %+v", name, cur, *first)
		}
	}
}

// (d) NetworkPolicies are opt-in and default-deny: the execution platform's
// namespaces must be admitted by Traefik's internal entryPoint (their platform
// RPCs), and every exec chart that admits Traefik must name Traefik's namespace.
func TestExecNetworkPolicyAdmitsPlatformNamespaces(t *testing.T) {
	_, tr := execRelease(t, "traefik")
	np, _ := tr["networkPolicy"].(map[string]any)
	from, _ := np["internalFrom"].([]any)
	seen := map[string]bool{}
	for _, f := range from {
		m, _ := f.(map[string]any)
		sel, _ := m["namespaceSelector"].(map[string]any)
		ml, _ := sel["matchLabels"].(map[string]any)
		if ns, ok := ml["kubernetes.io/metadata.name"].(string); ok {
			seen[ns] = true
		}
	}
	// paas-system: orchestrator/webhook; the admin services' own namespaces; registry: registry-admin.
	for _, ns := range []string{"paas-system", "application", "build", "config", "release", "registry", "workloadobs"} {
		if !seen[ns] {
			t.Errorf("traefik networkPolicy.internalFrom lacks namespace %s", ns)
		}
	}

	for _, name := range []string{"application-admin", "registry-admin"} {
		_, v := execRelease(t, name)
		if got := lookup(v, "networkPolicy.traefikNamespace"); got != "traefik" {
			t.Errorf("%s networkPolicy.traefikNamespace = %q, want traefik", name, got)
		}
	}
	_, zot := execRelease(t, "zot")
	zotPolicy, _ := zot["networkPolicy"].(map[string]any)
	allowed, _ := zotPolicy["allowedNamespaces"].([]any)
	for _, want := range []string{"traefik", "registry"} {
		found := false
		for _, a := range allowed {
			found = found || a == want
		}
		if !found {
			t.Errorf("zot networkPolicy.allowedNamespaces lacks %s", want)
		}
	}
}

// Workload Identity (ADR-0097): IAM fetches a cluster's JWKS over plain HTTP without
// credentials, but the API server's endpoint needs them, so Kind runs a
// `kubectl proxy` (k8s-oidc-proxy.yaml). project-admin's cluster entry must point at
// that Service, and the manifest must define it.
func TestWorkloadIdentityClusterPointsAtTheOIDCProxy(t *testing.T) {
	_, v := execRelease(t, "project-admin")
	clusters, ok := v["clusters"].([]any)
	if !ok || len(clusters) != 1 {
		t.Fatalf("project-admin clusters = %v, want exactly the default cluster", v["clusters"])
	}
	entry, _ := clusters[0].(map[string]any)
	jwks, _ := entry["jwks_url"].(string)
	m := regexp.MustCompile(`^http://([a-z0-9-]+)\.([a-z0-9-]+)\.svc\.cluster\.local:(\d+)/openid/v1/jwks$`).FindStringSubmatch(jwks)
	if m == nil {
		t.Fatalf("jwks_url = %q, want http://<service>.<namespace>.svc.cluster.local:<port>/openid/v1/jwks", jwks)
	}
	if issuer, _ := entry["oidc_issuer"].(string); issuer != "https://kubernetes.default.svc.cluster.local" {
		t.Errorf("oidc_issuer = %q, want the kind API server's service-account issuer", issuer)
	}
	raw, err := os.ReadFile("../k8s-oidc-proxy.yaml")
	if err != nil {
		t.Fatalf("k8s-oidc-proxy.yaml: %v", err)
	}
	manifest := string(raw)
	for _, want := range []string{"kind: Service\nmetadata:\n  name: " + m[1] + "\n  namespace: " + m[2], "port: " + m[3]} {
		if !strings.Contains(manifest, want) {
			t.Errorf("k8s-oidc-proxy.yaml lacks %q", want)
		}
	}
}

// workload-auth verifies JWTs of the same Hydra as mcp-adapter, so its JWKS URL
// and issuer must match; its audience is the gateway's (an MCP client's token
// must not open a deployed application), and the Orchestrator's ForwardAuth address
// must be its Service (ADR-0111, ADR-0122).
func TestExecWorkloadAuthAgreesWithItsCallers(t *testing.T) {
	wa, auth := execRelease(t, "workload-auth")
	_, mcp := execRelease(t, "mcp-adapter")
	_, orch := execRelease(t, "orchestrator")

	for _, key := range []string{"config.jwksURL", "config.jwtIssuer"} {
		want := lookup(mcp, key)
		if want == "" {
			t.Errorf("mcp-adapter %s is empty", key)
		}
		if got := lookup(auth, key); got != want {
			t.Errorf("workload-auth %s = %q, want mcp-adapter's %q", key, got, want)
		}
	}
	if got := lookup(auth, "config.jwtAudience"); got != "minerva-gateway" {
		t.Errorf("workload-auth config.jwtAudience = %q, want minerva-gateway", got)
	}
	want := "http://workload-auth." + wa.namespace + ".svc.cluster.local:8117"
	if got := lookup(orch, "config.workloadAuthAddress"); got != want {
		t.Errorf("orchestrator config.workloadAuthAddress = %q, want %q", got, want)
	}
}

// Traefik's public routes (routers.yml) reach these admin services on the
// Service's port 80, with no port in the backend URL. A chart default of
// another port renders a Service Traefik answers 502 for.
func TestExecAdminServicesServeTheirPublicRouteOnPort80(t *testing.T) {
	for _, name := range []string{"application-admin", "config-admin", "release-admin", "build-admin", "workloadobs-admin"} {
		raw, err := os.ReadFile(filepath.Join(helmChartsDir, name, "values.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		if err := yaml.Unmarshal(raw, &v); err != nil {
			t.Fatalf("%s values.yaml: %v", name, err)
		}
		svc, _ := v["service"].(map[string]any)
		if got := fmt.Sprint(svc["httpPort"]); got != "80" {
			t.Errorf("%s service.httpPort = %q, want 80 (routers.yml sends the public route to the Service without a port)", name, got)
		}
	}
}

// build-controller presents the Build Service's Hydra client to registry-admin's
// token endpoint as well as to Hydra. Its values hold a placeholder client ID for
// both, and bootstrap.sh's per-release overlay only replaces hydra.clientID, so
// bootstrap must overlay config.registryToken.clientID too or every push token
// request is refused with a 401 (bootstrap-placeholder).
func TestExecBuildControllerRegistryClientIDIsOverlaidByBootstrap(t *testing.T) {
	// Arrange
	_, v := execRelease(t, "build-controller")
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(stackScript), "bootstrap.sh"))
	if err != nil {
		t.Fatal(err)
	}

	// Act
	cfg, _ := v["config"].(map[string]any)
	rt, _ := cfg["registryToken"].(map[string]any)

	// Assert
	if rt["clientID"] != "bootstrap-placeholder" {
		t.Fatalf("registryToken.clientID = %v, want the bootstrap placeholder", rt["clientID"])
	}
	if !strings.Contains(string(raw), "registryToken:") {
		t.Error("bootstrap.sh never overlays config.registryToken.clientID for build-controller")
	}
}

// The token realm is the URL containerd on a node is redirected to when it
// pulls an Application image from zot. Nodes do not run in a Pod network, so
// `localhost` is the node itself, not `stack.sh forward`. The realm must be the
// in-cluster name of registry-admin's token listener (the one build-controller
// already uses) and the same in zot and registry-admin.
func TestExecRegistryTokenRealmIsReachableFromNodes(t *testing.T) {
	// Arrange
	_, zot := execRelease(t, "zot")
	_, reg := execRelease(t, "registry-admin")
	_, buildCtl := execRelease(t, "build-controller")

	// Act
	zotRealm := lookup(zot, "token.realm")
	regRealm := lookup(reg, "token.realm")
	pushURL := lookup(buildCtl, "config.registryToken.url")

	// Assert
	if zotRealm != regRealm {
		t.Errorf("zot token.realm = %q, want registry-admin's %q", zotRealm, regRealm)
	}
	if strings.Contains(regRealm, "localhost") {
		t.Errorf("token.realm = %q: a node cannot reach the host's port-forward", regRealm)
	}
	if regRealm != pushURL {
		t.Errorf("token.realm = %q, want build-controller's registryToken.url %q", regRealm, pushURL)
	}
}

// kubelet pulls go through the credential provider (ADR-0132): registry-admin must ask IAM to
// resolve the Pod's token, iam-admin must accept the pull audience the node plugin requests, and
// the static registry-kubelet-* ServiceAccounts must be gone from bootstrap.sh and zot.sh.
func TestExecKubeletPullPathIsWiredUp(t *testing.T) {
	// Arrange
	_, reg := execRelease(t, "registry-admin")
	_, iam := execRelease(t, "iam-admin")
	stack := readClusterFile(t, "stack.sh")

	// Act
	_, hasKubelet := reg["kubelet"]
	addr := lookup(reg, "iam.platformAdminAddr")
	audience := lookup(iam, "workloadIdentity.pullAudience")

	// Assert
	if hasKubelet {
		t.Error("registry-admin still sets the removed kubelet.* values")
	}
	if addr == "" {
		t.Error("registry-admin iam.platformAdminAddr is empty: the credential provider's token is never resolved")
	}
	if audience != "minerva-registry-pull" {
		t.Errorf("iam-admin workloadIdentity.pullAudience = %q, want the credential-provider.sh default minerva-registry-pull", audience)
	}
	for _, f := range []string{"bootstrap.sh", "zot.sh"} {
		if strings.Contains(readClusterFile(t, f), "registry-kubelet") {
			t.Errorf("%s still creates or hands out a static registry-kubelet credential", f)
		}
	}
	if strings.Count(stack, `"$HERE/credential-provider.sh" "$CLUSTER"`) != 2 {
		t.Error("stack.sh must install the credential provider on both `up` and `workload`")
	}
}

// The kubelet refuses a plugin that returns the Pod's ServiceAccount token as the password unless
// the provider's tokenAttributes.cacheType is Token ("credential provider plugin returned the
// service account token as the password which is not allowed ..."), so every pull would reach
// /token without credentials. Found on a real Kind pull (KEP-4412).
func TestCredentialProviderCachesByToken(t *testing.T) {
	// Arrange
	script := readClusterFile(t, "credential-provider.sh")

	// Act
	hasToken := strings.Contains(script, "cacheType: Token")
	hasSA := strings.Contains(script, "cacheType: ServiceAccount")

	// Assert
	if !hasToken || hasSA {
		t.Error("credential-provider.sh must set tokenAttributes.cacheType: Token, not ServiceAccount")
	}
}

// Without projectPlatformAdminAddr application-admin never reserves quota
// (ADR-0097), so CreateApplication would silently stay unbounded on Kind.
func TestExecApplicationAdminEnforcesQuota(t *testing.T) {
	// Arrange
	_, app := execRelease(t, "application-admin")

	// Act
	addr := lookup(app, "config.projectPlatformAdminAddr")

	// Assert
	if addr == "" {
		t.Error("application-admin config.projectPlatformAdminAddr is empty: ReserveQuota is never called")
	}
}

// IAM Admin's WorkloadIdentityBinding and token-exchange RPCs (ADR-0063/0067) need
// project-admin's and application-admin's internal listeners (through Traefik's
// internal entryPoint) and a Hydra jwt-bearer client. The exchanged token's audience is
// Hydra's token URL, which the orchestrator stamps on every Pod's projected token, so
// iam-admin's derivation from hydra.publicURL must equal it.
func TestExecIAMAdminServesWorkloadIdentity(t *testing.T) {
	_, iam := execRelease(t, "iam-admin")
	_, orch := execRelease(t, "orchestrator")

	const internal = "traefik-internal.traefik.svc.cluster.local:8001"
	for _, key := range []string{"workloadIdentity.projectPlatformAddr", "applicationPlatformAddr"} {
		if got := lookup(iam, key); got != internal {
			t.Errorf("iam-admin %s = %q, want %q", key, got, internal)
		}
	}
	clientID := lookup(iam, "workloadIdentity.clientID")
	if clientID == "" {
		t.Fatal("iam-admin workloadIdentity.clientID is empty")
	}
	// Hydra demands its own urls.self.public + /oauth2/token as the assertion's aud.
	_, hydra := execRelease(t, "hydra")
	want := strings.TrimSuffix(lookup(hydra, "urls.publicURL"), "/") + "/oauth2/token"
	if got := lookup(iam, "workloadIdentity.audience"); got != want {
		t.Errorf("iam-admin workloadIdentity.audience = %q, want Hydra's %q", got, want)
	}
	if got := lookup(orch, "config.workloadIdentityAudience"); got != want {
		t.Errorf("orchestrator config.workloadIdentityAudience = %q, want Hydra's %q", got, want)
	}

	// The client must exist in Hydra with the jwt-bearer grant, registered by bootstrap.sh
	// with the secret stack.sh puts in the Secret the chart reads.
	bootstrap, err := os.ReadFile("../bootstrap.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{clientID, "urn:ietf:params:oauth:grant-type:jwt-bearer", "workload_identity"} {
		if !strings.Contains(string(bootstrap), want) {
			t.Errorf("bootstrap.sh does not register the Hydra client (%q missing)", want)
		}
	}
	secret := lookup(iam, "workloadIdentity.clientSecretRef.name")
	stack, err := os.ReadFile("../stack.sh")
	if err != nil {
		t.Fatal(err)
	}
	if secret == "" || !strings.Contains(string(stack), "iam "+secret+" ") {
		t.Errorf("stack.sh does not create Secret %q in the iam namespace", secret)
	}
}

// Each execution-platform admin service records audit events through audit-writer, and
// audit-writer binds an event's source_service to the trusted ServiceAccount's
// service_name claim (services/audit/auth.go). So the chart's sourceService must equal
// the name bootstrap.sh registers the service under, and writerAddr must be the ingest
// listener every other audited service uses.
func TestExecAdminServicesRecordAuditEvents(t *testing.T) {
	bootstrap, err := os.ReadFile("../bootstrap.sh")
	if err != nil {
		t.Fatal(err)
	}
	wantAddr := "audit-writer.audit.svc.cluster.local:9096"

	for _, name := range []string{"application", "config", "release", "build"} {
		_, values := execRelease(t, name+"-admin")
		if got := lookup(values, "audit.writerAddr"); got != wantAddr {
			t.Errorf("%s-admin audit.writerAddr = %q, want %q", name, got, wantAddr)
		}
		if got := lookup(values, "audit.sourceService"); got != name {
			t.Errorf("%s-admin audit.sourceService = %q, want %q", name, got, name)
		}
		if !strings.Contains(string(bootstrap), "--service-name="+name+" ") &&
			!strings.Contains(string(bootstrap), "--service-name="+name+"\n") {
			t.Errorf("bootstrap.sh does not register a trusted ServiceAccount with --service-name=%s", name)
		}
	}
}
