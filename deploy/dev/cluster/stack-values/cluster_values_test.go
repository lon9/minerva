package stackvalues

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// clusters/<cluster>/<release>.yaml layers a workload-only cluster's own values (the Platform's
// public address, its apps domain) over the shared ones (docs/todo/multi-cluster-helm-implementation-todo.md).

func clusterValueFiles(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("clusters/*/*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no clusters/*/*.yaml (err=%v)", err)
	}
	return files
}

func TestClusterValuesNameAWorkloadReleaseAndOnlyKnownKeys(t *testing.T) {
	// Arrange
	workload := map[string]release{}
	for _, w := range loadWorkloadReleases(t) {
		workload[w.name] = w.release
	}

	for _, f := range clusterValueFiles(t) {
		name := strings.TrimSuffix(filepath.Base(f), ".yaml")
		// Act
		r, ok := workload[name]

		// Assert
		if !ok {
			t.Errorf("%s: %s is not in %s", f, name, workloadManifestFile)
			continue
		}
		var got, defaults map[string]any
		readYAML(t, f, &got)
		readYAML(t, filepath.Join(helmChartsDir, r.chart, "values.yaml"), &defaults)
		if missing := unknownKey("", got, defaults); missing != "" {
			t.Errorf("%s sets %s, which chart %s does not define", f, missing, r.chart)
		}
	}
}

func readYAML(t *testing.T, path string, out *map[string]any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(raw, out); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

// unknownKey returns the first dotted path in got that defaults lacks ("" if none). A key whose
// default is an empty map is free-form (labels, resources) and not descended into.
func unknownKey(prefix string, got, defaults map[string]any) string {
	for k, v := range got {
		d, ok := defaults[k]
		if !ok {
			return prefix + k
		}
		gm, gIsMap := v.(map[string]any)
		dm, dIsMap := d.(map[string]any)
		if gIsMap && dIsMap && len(dm) > 0 {
			if m := unknownKey(prefix+k+".", gm, dm); m != "" {
				return m
			}
		}
	}
	return ""
}

func TestClusterValuesDialOnlyPortsThePlatformExposes(t *testing.T) {
	// Arrange
	exposed := map[string]bool{}
	raw, err := os.ReadFile("../platform-expose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`nodePort: (\d+)`).FindAllStringSubmatch(string(raw), -1) {
		exposed[m[1]] = true
	}
	dial := regexp.MustCompile(`minerva-dev-control-plane:(\d+)`)

	for _, f := range clusterValueFiles(t) {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		// Act
		for _, m := range dial.FindAllStringSubmatch(string(b), -1) {
			// Assert
			if !exposed[m[1]] {
				t.Errorf("%s dials node port %s, which platform-expose.yaml does not publish", f, m[1])
			}
		}
	}
}

func TestClusterValuesRenderWithTheSharedValues(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	workload := map[string]release{}
	for _, w := range loadWorkloadReleases(t) {
		workload[w.name] = w.release
	}
	for _, f := range clusterValueFiles(t) {
		name := strings.TrimSuffix(filepath.Base(f), ".yaml")
		r, ok := workload[name]
		if !ok || name == "workload-rbac" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			// Act
			out, err := exec.Command("helm", "template", name, filepath.Join(helmChartsDir, r.chart),
				"--namespace", r.namespace, "-f", "_global.yaml", "-f", name+".yaml", "-f", f).CombinedOutput()

			// Assert
			if err != nil {
				t.Fatalf("helm template %s: %v\n%s", name, err, out)
			}
			// This cluster's alerts go straight to the webhook: its Prometheus dials the
			// Platform for nothing.
			if name == "prometheus" {
				return
			}
			// The OTLP route's public name (ADR-0131) also reaches the Platform.
			if !strings.Contains(string(out), "minerva-dev-control-plane") && !strings.Contains(string(out), "otlp.minerva.example") {
				t.Errorf("%s: rendered output never reaches the Platform node", name)
			}
		})
	}
}

// A workload-only cluster runs its own iam-nodeagent (the production shape): workload-auth talks to it
// over the socket, and only the node agent's upstream connection crosses to the Platform's IAM Authz.
func TestWorkloadAuthInAWorkloadOnlyClusterUsesTheLocalNodeAgentSocket(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	// Act
	out, err := exec.Command("helm", "template", "workload-auth", filepath.Join(helmChartsDir, "workload-auth"),
		"-f", "workload-auth.yaml", "-f", "clusters/wl2/workload-auth.yaml").CombinedOutput()

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "hostPath") {
		t.Error("workload-auth in wl2 does not mount the node agent's socket directory")
	}
}

func TestWorkloadNodeAgentReachesThePlatformIAMAuthz(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	// Act
	out, err := exec.Command("helm", "template", "iam-nodeagent", filepath.Join(helmChartsDir, "iam-nodeagent"),
		"-f", "iam-nodeagent.yaml", "-f", "clusters/wl2/iam-nodeagent.yaml").CombinedOutput()

	// Assert: the node agent dials the Traefik workload entryPoint (NodePort 30802) over mutual TLS and
	// verifies it under the route's host name (the SNI and :authority the iam-authz router matches).
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, want := range []string{
		"minerva-dev-control-plane:30802",
		"iam-nodeagent-backend-tls",
		"IAM_NODEAGENT_BACKEND_TLS_SERVER_NAME",
		"iam-authz.minerva.example",
	} {
		if !strings.Contains(string(out), want) {
			t.Errorf("wl2's node agent manifest lacks %q", want)
		}
	}
	if strings.Contains(string(out), ":30095") {
		t.Error("wl2's node agent still dials the plaintext iam-authz NodePort")
	}
}

// wl2 has no Hydra Service of its own; a cluster-local JWKS URL makes every token fail verification
// (401), so workload-auth must read the Platform's Hydra through its NodePort.
func TestWorkloadAuthInAWorkloadOnlyClusterReadsJWKSFromThePlatformHydra(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	// Act
	out, err := exec.Command("helm", "template", "workload-auth", filepath.Join(helmChartsDir, "workload-auth"),
		"-f", "workload-auth.yaml", "-f", "clusters/wl2/workload-auth.yaml").CombinedOutput()

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	if strings.Contains(string(out), "hydra-public.hydra.svc.cluster.local:4444/.well-known") {
		t.Error("workload-auth in wl2 reads JWKS from a cluster-local Hydra Service that does not exist there")
	}
	if !strings.Contains(string(out), "minerva-dev-control-plane:30444/.well-known/jwks.json") {
		t.Error("workload-auth in wl2 does not read JWKS from the Platform Hydra NodePort")
	}
}

// stack-values/clusters/<id>/ is named by the cluster id (minerva-dev-wl2 -> wl2). Looking it up by
// the kind cluster name silently applied none of the per-cluster values.
func TestStackShLayersPerClusterValuesByClusterID(t *testing.T) {
	script, err := os.ReadFile("../stack.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`CLUSTER_ID=${CLUSTER#minerva-dev-}`, `clusters/$CLUSTER_ID/$name.yaml`} {
		if !strings.Contains(string(script), want) {
			t.Errorf("stack.sh does not contain %q", want)
		}
	}
	if strings.Contains(string(script), `clusters/$CLUSTER/`) {
		t.Error("stack.sh looks per-cluster values up by the kind cluster name, not the cluster id")
	}
}

// workload-rbac (serviceAccounts.create) puts the Platform services' ServiceAccounts in their own
// namespaces; on a workload-only cluster stack.sh has to create those first.
func TestStackShWorkloadCreatesTheKubeClusterNamespaces(t *testing.T) {
	script, err := os.ReadFile("../stack.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), `"$VALUES/kube-clusters.tsv")`) ||
		!strings.Contains(string(script), `ensure_namespace "$ns"; done < <(grep`) {
		t.Error("stack.sh workload does not ensure the namespaces listed in kube-clusters.tsv")
	}
}

// The orchestrator, build-controller and routing-controller charts create their own ServiceAccounts;
// workload-rbac (serviceAccounts.create) creating them too fails the controller's install with a
// Helm ownership conflict.
func TestWorkloadRBACServiceAccountsDoNotCollideWithTheControllerCharts(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	out, err := exec.Command("helm", "template", "workload-rbac", filepath.Join(helmChartsDir, "workload-rbac"),
		"--set", "serviceAccounts.create=true").CombinedOutput()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, name := range []string{"orchestrator", "build-controller", "routing-controller"} {
		sa := regexp.MustCompile(`(?m)^kind: ServiceAccount\nmetadata:\n  name: ` + name + `\n`)
		if sa.Match(out) {
			t.Errorf("workload-rbac creates ServiceAccount %s, which its own chart already creates", name)
		}
	}
}

// bootstrap.sh copies the controllers' Hydra client Secrets into a workload-only cluster after the
// Platform is up; waiting for those Pods during `stack.sh workload` would always time out.
func TestStackShDoesNotWaitForPodsThatNeedBootstrapSecrets(t *testing.T) {
	script, err := os.ReadFile("../stack.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), "build-controller | database-backup-credentials) wait=()") {
		t.Error("stack.sh waits for build-controller / database-backup-credentials, whose Secret arrives from bootstrap.sh")
	}
}

// project-admin only knows the clusters it is told about (Workload Identity, ADR-0097): the overlay
// that lists wl2 next to "default" has to be written before project-admin is installed, and the JWKS
// proxy it points at has to take the cluster id and the kubectl image from the script.
func TestWorkloadClustersAreRegisteredWithProjectAdminBeforeItIsInstalled(t *testing.T) {
	stack, err := os.ReadFile("../stack.sh")
	if err != nil {
		t.Fatal(err)
	}
	pre := string(stack)
	i := strings.Index(pre, "pre_install_project_admin() {")
	if i < 0 || !strings.Contains(pre[i:i+700], "write_project_admin_clusters_overlay") {
		t.Error("pre_install_project_admin does not write the project-admin clusters overlay")
	}
	proxy, err := os.ReadFile("../k8s-oidc-proxy-workload.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"k8s-oidc-proxy-CLUSTER_ID", "KUBECTL_IMAGE", "--kubeconfig=/etc/k8s-oidc/kubeconfig"} {
		if !strings.Contains(string(proxy), want) {
			t.Errorf("k8s-oidc-proxy-workload.yaml lacks %q", want)
		}
	}
}

// wl2's orchestrator sends deploy notifications with its own Hydra client: the chart needs the Secret
// reference and a client id at render time, and bootstrap.sh must register a per-cluster ServiceAccount
// (service group, no service name) and write the id where the chart reads it.
func TestWorkloadOrchestratorSendsDeployNotificationsWithItsOwnClusterClient(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	// Act
	out, err := exec.Command("helm", "template", "orchestrator", filepath.Join(helmChartsDir, "orchestrator"),
		"-f", "orchestrator.yaml", "-f", "clusters/wl2/orchestrator.yaml").CombinedOutput()

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, want := range []string{
		"ORCHESTRATOR_NOTIFICATION_WORKER_ADDR", "minerva-dev-control-plane:30802",
		"orchestrator-notification-hydra-client",
	} {
		if !strings.Contains(string(out), want) {
			t.Errorf("wl2 orchestrator does not render %q", want)
		}
	}
	bootstrap, err := os.ReadFile("../bootstrap.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"orchestrator-${wl#minerva-dev-}"`,
		"orchestrator:paas-system:orchestrator-notification-hydra-client",
		"--service-group=orchestrator",
		"OVERLAY_KEY=notification OVERLAY_FIELD=hydraClientID",
	} {
		if !strings.Contains(string(bootstrap), want) {
			t.Errorf("bootstrap.sh lacks %q", want)
		}
	}
	stack, err := os.ReadFile("../stack.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stack), "ensure_secret_if_absent paas-system orchestrator-notification-hydra-client") {
		t.Error("stack.sh workload does not create the placeholder Secret the orchestrator Pod needs to start")
	}
}
