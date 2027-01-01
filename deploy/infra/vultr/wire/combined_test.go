package wire_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The combined layout's steps, with every cluster and node call stubbed to record itself.
type combinedRun struct{ dir string }

func newCombinedRun(t *testing.T) combinedRun {
	t.Helper()
	r := combinedRun{dir: t.TempDir()}
	for _, f := range []string{"postgres-backup.env", "etcd-backup.env", "backup-destination.env"} {
		r.write(t, f, "ACCESS_KEY_ID=id-"+f+"\nACCESS_SECRET_KEY=key-"+f+"\n")
	}
	return r
}

func (r combinedRun) write(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (r combinedRun) run(t *testing.T, call string) (string, []string, error) {
	t.Helper()
	for _, f := range []string{"wire.sh", "combined.sh", "servers.sh", "prereqs.sh"} {
		mustRead(t, f)
	}
	calls := filepath.Join(r.dir, "calls")
	_ = os.Remove(calls)
	script := `set -euo pipefail
. ./wire.sh
D=$1; STATE=$D/state CALLS=$D/calls PD=mc.example.com IDS= DATA_IDS= LAYOUT=combined PLATFORM_ARCH=amd64 MC_STORAGE_ID= MC_NATS_ID=
OUT='` + strings.ReplaceAll(threeServers, "\n", "") + `'
MINERVA_ACME_EMAIL=a@example.com MINERVA_BACKUP_ENDPOINT=https://s3.backup.test MINERVA_BACKUP_BUCKET=replica
MINERVA_BACKUP_CREDENTIALS_FILE=$D/backup-destination.env MINERVA_POSTGRES_BACKUP_CREDENTIALS_FILE=$D/postgres-backup.env
MINERVA_ETCD_BACKUP_CREDENTIALS_FILE=$D/etcd-backup.env CF_TOKEN_FILE=$D/postgres-backup.env
mkdir -p $STATE/bootstrap $STATE/work/platform; touch $STATE/kubeconfig-platform $STATE/work/platform/seaweedfs.yaml $STATE/work/platform/seaweedfs-meta.yaml
rec() { echo "$*" >>"$CALLS"; }
log() { :; }
k() { shift; rec "k $*"; case "$*" in *"get secret operator"*"-o json") echo "{\"metadata\":{\"name\":\"$5\",\"uid\":\"u1\",\"labels\":{\"made-by\":\"generator\"}},\"data\":{\"seed\":\"c2VlZA==\"}}"; return ;; *"get secret"*) return 1 ;; esac; [ -t 0 ] || cat >/dev/null; }
helm() { rec "helm $*"; }; helmfile() { rec "helmfile $*"; }
ssh_node() { rec "ssh $*"; cat >/dev/null; }
wait_server() { rec "wait_server $1"; }
apply_created() { shift; rec "created $*"; }
ensure_namespaces() { rec "namespaces $*"; }; vendor_charts() { :; }; merge_bootstrap() { :; }
install_cert_manager() { rec cert-manager; }; apply_dns01_issuer() { rec issuer; }; wait_certificate() { rec "certificate $2/$3"; }
install_seaweedfs() { rec "seaweedfs $*"; }; dev_stack() { rec "dev_stack $*"; }; restart_coredns() { :; }
apply_knative() { rec knative; }
` + call + ` </dev/null`
	out, err := exec.Command("bash", "-c", script, "bash", r.dir).CombinedOutput()
	raw, _ := os.ReadFile(calls)
	return string(out), strings.Split(strings.TrimSpace(string(raw)), "\n"), err
}

func indexOf(calls []string, part string) int {
	return slices.IndexFunc(calls, func(c string) bool { return strings.Contains(c, part) })
}

func TestCombinedPrereqsInstallInTheOrderTheyDependOnEachOther(t *testing.T) {
	out, calls, err := newCombinedRun(t).run(t, "step_prereqs platform")

	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	last := -1
	for _, want := range []string{
		"cert-manager", "longhorn", "name=cloudnative-pg sync", "name=plugin-barman-cloud sync",
		"helm --kubeconfig", "wait cluster/seaweedfs-meta", "seaweedfs platform", "provision_secrets", "pre_install_valkey", "pre_install_nats_tenant", "deploy/k8s-oidc-proxy", "knative",
	} {
		at := slices.IndexFunc(calls[last+1:], func(c string) bool { return strings.Contains(c, want) })
		if at < 0 {
			t.Fatalf("%q is missing after step %d:\n%s", want, last, strings.Join(calls, "\n"))
		}
		last += 1 + at
	}
	for _, want := range []string{
		"-n paas-storage secret generic seaweedfs-meta-backup-credentials", "-n postgres secret generic postgres-backup-credentials",
		"-n kube-system secret generic etcd-snapshot-destination", "certificate traefik/apps-wildcard", "certificate nats-tenant/nats-tenant",
		"-n paas-storage secret generic seaweedfs-meta-seaweedfs --type=kubernetes.io/basic-auth",
	} {
		if indexOf(calls, want) < 0 {
			t.Errorf("%q is missing:\n%s", want, strings.Join(calls, "\n"))
		}
	}
	if all := strings.Join(calls, "\n") + out; strings.Contains(all, "key-postgres-backup.env") || strings.Contains(all, "key-etcd-backup.env") {
		t.Error("a credential is on a command line or in the output")
	}
}

// What the dev stack does around a release has to happen in production too, or be of no use there.
// A hook nobody carried over is found only when that release's Pods do not start.
func TestEveryDevStackHookIsAccountedForInTheCombinedLayout(t *testing.T) {
	elsewhere := map[string]string{
		"pre_install_cloudnative_pg":      "vendor_charts",
		"pre_install_plugin_barman_cloud": "vendor_charts",
		"pre_install_kube_state_metrics":  "vendor_charts",
		"pre_install_flagger":             "vendor_charts",
		"post_install_postgres":           "the helmfile's postsync hook",
		"pre_install_orchestrator":        "apply_knative",
		"pre_install_prometheus":          "ensure_alertmanager_*",
		"pre_install_project_admin":       "apply_oidc_proxy; the clusters list is in mc_combined_values",
		"pre_install_iam_nodeagent":       "only another cluster's node agent needs mutual TLS",
		"pre_install_traefik":             "the certificate is DNS-01's; mutual TLS serves other clusters only",
		"post_install_traefik":            "the wildcard certificate is publicly trusted: no CA to copy",
		"pre_install_routing_controller":  "development fixtures",
		"pre_install_storage_cell":        "removes what the host-run dev stack applied by hand",
		"pre_install_workload_rbac":       "removes what the host-run dev stack applied by hand",
		"pre_install_paas_crds":           "adopts CRDs the host-run dev stack applied by hand",
		"pre_install_zot":                 "removes what the host-run dev stack applied by hand",
		"post_install_zot":                "nodes pull through the public registry name",
		"post_install_registry_admin":     "nodes pull through the public registry name",
	}
	steps := mustRead(t, "combined-prereqs.sh")
	hooks := regexp.MustCompile(`(?m)^((?:pre|post)_install_\w+)\(\)`).FindAllStringSubmatch(mustRead(t, "../../../dev/cluster/stack.sh"), -1)
	if len(hooks) < 10 {
		t.Fatalf("found only %d hooks in stack.sh", len(hooks))
	}
	for _, h := range hooks {
		if elsewhere[h[1]] == "" && !strings.Contains(steps, "dev_stack platform "+h[1]) {
			t.Errorf("%s: call it in prereqs_combined, or say here why the combined layout does without it", h[1])
		}
	}
}

// The Alertmanager Pod does not start without a Secret its values name.
func TestCombinedPrereqsMakeTheAlertmanagerSecretsTheExampleNames(t *testing.T) {
	steps, example := mustRead(t, "combined-prereqs.sh"), mustRead(t, "../../../examples/platform/prometheus.yaml")
	for secret, step := range map[string]string{
		"alertmanager-webhook":      "ensure_alertmanager_webhook_secret",
		"alertmanager-heartbeat":    "ensure_alertmanager_heartbeat_secret",
		"alertmanager-bridge-token": "ensure_alertmanager_bridge_secrets",
	} {
		if !strings.Contains(example, "name: "+secret) || !strings.Contains(steps, "dev_stack platform "+step+"\n") {
			t.Errorf("%s: want it in the example and %s in prereqs_combined", secret, step)
		}
	}
}

// One complete list, before anything is installed.
func TestCombinedPrereqsNameEverythingThatIsMissingFirst(t *testing.T) {
	r := newCombinedRun(t)
	r.write(t, "etcd-backup.env", "ACCESS_KEY_ID=only\n")
	if err := os.Remove(filepath.Join(r.dir, "postgres-backup.env")); err != nil {
		t.Fatal(err)
	}

	out, calls, err := r.run(t, "unset MINERVA_BACKUP_ENDPOINT; step_prereqs platform")

	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{"MINERVA_BACKUP_ENDPOINT", "postgres-backup.env", "etcd-backup.env"} {
		if !strings.Contains(out, want) {
			t.Errorf("%s is not named:\n%s", want, out)
		}
	}
	if strings.Join(calls, "") != "" {
		t.Errorf("changed something: %v", calls)
	}
}

func TestCombinedKeysAreMadeOnce(t *testing.T) {
	r := newCombinedRun(t)
	read := func() string {
		if out, _, err := r.run(t, "combined_backup_secrets"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return mustRead(t, filepath.Join(r.dir, "state/bootstrap/etcd-encryption.key")) + mustRead(t, filepath.Join(r.dir, "state/bootstrap/seaweedfs-meta.password"))
	}
	if first, second := read(), read(); first != second || len(first) < 64 {
		t.Error("a rerun makes new keys: the older snapshots could not be read")
	}
}

// The tenant NATS trusts only what these keys sign, and nothing outside the cluster had them.
func TestCombinedKeepsTheNATSOperatorKeysAndPutsThemBackWhereTheyAreMissing(t *testing.T) {
	r := newCombinedRun(t)
	files := []string{"state/bootstrap/nats-operator.json", "state/bootstrap/nats-operator-identity.json"}

	// Act: the first installation, with nothing saved.
	out, calls, err := r.run(t, "combined_nats_tenant")

	// Assert
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if indexOf(calls, "create -f") >= 0 {
		t.Errorf("restored keys nobody saved: %v", calls)
	}
	for _, f := range files {
		saved := mustRead(t, filepath.Join(r.dir, f))
		if !strings.Contains(saved, `"seed": "c2VlZA=="`) || !strings.Contains(saved, `"made-by": "generator"`) || strings.Contains(saved, "uid") {
			t.Errorf("%s = %s, want the key without what belongs to the old object", f, saved)
		}
		if info, err := os.Stat(filepath.Join(r.dir, f)); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v, want mode 0600", f, info, err)
		}
	}
	if strings.Contains(out+strings.Join(calls, ""), "c2VlZA") {
		t.Error("a key is in the output or on a command line")
	}

	// Act: a new cluster without them (the stub answers a plain "get secret" with an error).
	_, calls, err = r.run(t, "combined_nats_tenant")

	// Assert: before the generator, which would make another operator.
	if err != nil {
		t.Fatal(err)
	}
	generator := indexOf(calls, "pre_install_nats_tenant")
	for _, f := range files {
		if at := indexOf(calls, "create -f "+filepath.Join(r.dir, f)); at < 0 || at > generator {
			t.Errorf("%s is not put back before the generator runs: %v", f, calls)
		}
	}

	// Act: a cluster that has them.
	_, calls, err = r.run(t, `k() { shift; rec "k $*"; case "$*" in *json) echo '{"metadata":{},"data":{}}' ;; esac; }; combined_nats_tenant`)

	// Assert
	if err != nil || indexOf(calls, "create -f") >= 0 {
		t.Errorf("replaced the cluster's own keys: %v %v", err, calls)
	}
}

func TestCombinedNodeStepsVisitEveryServerOneAtATime(t *testing.T) {
	for step, call := range map[string]string{
		"registry-auth":    "require_registry_auth() { REGISTRY_HOST=r.test REGISTRY_USER=u REGISTRY_TOKEN=t; }; step_registry_auth",
		"pull-credentials": "go() { while [ $# -gt 0 ]; do [ \"$1\" != -o ] || touch \"$2\"; shift; done; }; flock() { :; }; make_tmp; MKTMP2=$MKTMP; make_tmp() { MKTMP=$MKTMP2; touch $MKTMP/registry-credential-provider; }; step_pull_credentials platform",
	} {
		t.Run(step, func(t *testing.T) {
			out, calls, err := newCombinedRun(t).run(t, call)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			var order []string
			for _, c := range calls {
				if strings.Contains(c, "systemctl restart k3s") || strings.HasPrefix(c, "wait_server") {
					order = append(order, strings.Fields(c)[0]+" "+strings.Fields(c)[1])
				}
			}
			want := []string{"ssh n1", "wait_server n1", "ssh n2", "wait_server n2", "ssh n3", "wait_server n3"}
			if !slices.Equal(order, want) {
				t.Errorf("restarts %v, want %v", order, want)
			}
		})
	}
}

func TestCombinedEnvTakesTheSingleClusterHelmfile(t *testing.T) {
	out, _, err := newCombinedRun(t).run(t, "step_env platform")
	if err != nil || !strings.Contains(out, "deploy/helmfile/helmfile.yaml.gotmpl sync") {
		t.Errorf("%v\n%s", err, out)
	}
	_, calls, err := newCombinedRun(t).run(t, "step_apply_bootstrap")
	if err != nil || indexOf(calls, "helmfile/helmfile.yaml.gotmpl sync") < 0 {
		t.Errorf("%v\n%v", err, calls)
	}
}

// The helmfile must install the Collector exactly when the rendered values send traces to it, whatever
// MINERVA_TRACING is by the time `env` runs.
func TestCombinedEnvInstallsTracingWhenTheValuesExportTraces(t *testing.T) {
	for name, tc := range map[string]struct{ values, want string }{
		"exported":     {"otlpEndpoint: http://otel-collector:4317", "export MINERVA_TRACING=1"},
		"not exported": {"replicas: 2", "unset MINERVA_TRACING"},
	} {
		t.Run(name, func(t *testing.T) {
			// Act
			out, _, err := newCombinedRun(t).run(t, `mkdir -p $STATE/work/platform/values; echo "`+tc.values+`" >$STATE/work/platform/values/iam-admin.yaml; step_env platform`)

			// Assert
			if err != nil || !strings.Contains(out, tc.want+"\n") {
				t.Errorf("%v\n%s\nwant %s", err, out, tc.want)
			}
		})
	}
}

// The chart's Job that closes the databases waits for Postgres. On a first install that includes pulling
// the images and creating the volumes: the Job must get as long as the installation itself does.
func TestCombinedPostgresGetsAsLongAsItsInstallation(t *testing.T) {
	_, calls, err := newCombinedRun(t).run(t, "install_combined_storage")
	if err != nil {
		t.Fatal(err)
	}
	i := indexOf(calls, "seaweedfs-meta")
	if i < 0 || !strings.Contains(calls[i], "revokePublicConnect.timeoutSeconds=840") || !strings.Contains(calls[i], "--timeout 15m") {
		t.Errorf("seaweedfs-meta keeps the chart's short deadline: %v", calls)
	}
	// The helmfile gives every release 600 seconds.
	if out := render(t, ". combined.sh; mc_combined_values postgres mc.example.com amd64"); !strings.Contains(out, "timeoutSeconds: 580") {
		t.Errorf("postgres keeps the chart's short deadline:\n%s", out)
	}
}

func TestCombinedLonghornMovesPodsOffADeadNode(t *testing.T) {
	out := render(t, ". combined.sh; mc_longhorn_values")
	for _, want := range []string{"nodeDownPodDeletionPolicy: delete-both-statefulset-and-deployment-pod", "defaultClassReplicaCount: 2", "defaultClass: true"} {
		if !strings.Contains(out, want) {
			t.Errorf("Longhorn's values lack %q:\n%s", want, out)
		}
	}
}

// The UI asks for no login and can delete volumes; the chart's own policies leave it open.
func TestCombinedLonghornClosesItsUI(t *testing.T) {
	var v struct {
		ExtraObjects []struct {
			Kind     string
			Metadata struct{ Namespace string }
			Spec     map[string]any
		} `yaml:"extraObjects"`
	}
	if err := yaml.Unmarshal([]byte(render(t, ". combined.sh; mc_longhorn_values")), &v); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"podSelector": map[string]any{"matchLabels": map[string]any{"app": "longhorn-ui"}},
		"policyTypes": []any{"Ingress"},
	}
	if len(v.ExtraObjects) != 1 || v.ExtraObjects[0].Kind != "NetworkPolicy" || v.ExtraObjects[0].Metadata.Namespace != "longhorn-system" ||
		!reflect.DeepEqual(v.ExtraObjects[0].Spec, want) {
		t.Errorf("extraObjects = %+v, want one policy that admits nobody to the UI", v.ExtraObjects)
	}
}

// What answers without a login must be closed. The public API's entryPoint is open to tenants by
// design, on an address that depends on the check's node: its login is checked, not its port.
func TestCombinedIsolationProbesTheUnauthenticatedServices(t *testing.T) {
	out := render(t, `. combined.sh; mc_combined_isolation_values mc.example.com "203.0.113.1" ns1 a:1 b:2 own ns2/fn`)
	for _, target := range []string{
		`"longhorn-frontend.longhorn-system.svc.cluster.local", port: 80`,
		`"activator-service.knative-serving.svc.cluster.local", port: 80`,
		`"autoscaler.knative-serving.svc.cluster.local", port: 8080`,
		`"kube-state-metrics.kube-system.svc.cluster.local", port: 8080`,
		`"otel-collector.monitoring.svc.cluster.local", port: 4317`,
		`"jaeger.monitoring.svc.cluster.local", port: 16686`,
	} {
		if !strings.Contains(out, "host: "+target+", expect: closed") {
			t.Errorf("not probed: %s\n%s", target, out)
		}
	}
	if strings.Contains(out, "port: 8000") {
		t.Errorf("a node's port 8000 has no fixed answer:\n%s", out)
	}
	var v isolationValues
	if err := yaml.Unmarshal([]byte(out), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.HTTPProbes) != 3 || v.HTTPProbes[0].Host != "api.mc.example.com" || v.HTTPProbes[0].ExpectStatus != 401 {
		t.Errorf("HTTP probes = %+v, want the public API to answer 401", v.HTTPProbes)
	}
}

func TestCombinedIsolationProbesCoverEveryNode(t *testing.T) {
	out := render(t, `. combined.sh; mc_combined_isolation_values mc.example.com "203.0.113.1 10.0.0.1 10.0.0.2" ns1 a:1 b:2 own ns2/fn`)
	for _, ip := range []string{"203.0.113.1", "10.0.0.1", "10.0.0.2"} {
		for _, port := range []string{"6443", "10250", "2379"} {
			if !strings.Contains(out, `host: "`+ip+`", port: `+port+`, expect: closed`) {
				t.Errorf("%s:%s is not probed", ip, port)
			}
		}
	}
}
