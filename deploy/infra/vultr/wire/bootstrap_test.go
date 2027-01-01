package wire_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runBootstrap runs the dev stack's bootstrap.sh, which `wire.sh bootstrap` reuses, against
// stand-ins: a CLI that creates every ServiceAccount, and a cluster without the Deployments named
// in missing. It returns the output and the kubectl calls.
func runBootstrap(t *testing.T, missing ...string) (string, string, error) {
	t.Helper()
	return runBootstrapWith(t, "", missing...)
}

// runBootstrapWith also bootstraps the workload clusters (space separated ids). The calls then hold
// helm's and the CLI's too; those against a workload cluster start with "[<id>] ". missing names
// Deployments the Platform (not the workload clusters) does not run.
func runBootstrapWith(t *testing.T, workloads string, missing ...string) (string, string, error) {
	t.Helper()
	dir := t.TempDir()
	bin, calls := filepath.Join(dir, "bin"), filepath.Join(dir, "calls")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, id := range strings.Fields(workloads) {
		if err := os.WriteFile(filepath.Join(dir, "kubeconfig-"+id), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	prefix := `case ${KUBECONFIG##*/} in kubeconfig-*) cluster="[${KUBECONFIG##*kubeconfig-}] " ;; *) cluster= ;; esac
`
	kubectl := `#!/bin/sh
` + prefix + `echo "$cluster$*" >>` + calls + `
[ -n "$cluster" ] || for m in ` + strings.Join(missing, " ") + `; do
  case " $* " in *" get deployment $m "*) exit 0 ;; *" deploy/$m "*) echo "Error from server (NotFound): deployments.apps \"$m\" not found" >&2; exit 1 ;; esac
done
case "$*" in
  *"get deployment "*) echo deployment.apps/found ;;
  *"apply -f -"*) cat >/dev/null ;;
esac
`
	// `clusters list` answers with every workload cluster already ACTIVE, so activating them (which
	// the dev bootstrap does for a STANDBY one) is a no-op here, unless a test sets another state.
	state := "ACTIVE"
	if v := os.Getenv("STUB_CLUSTER_STATE"); v != "" {
		state = v
	}
	var registered []string
	for _, id := range strings.Fields(workloads) {
		registered = append(registered, fmt.Sprintf(`{"clusterId":%q,"state":%q,"connectionFingerprint":"fp"}`, id, state))
	}
	clusterList := "[" + strings.Join(registered, ",") + "]"
	// The CLI is started as `flock <lock> go run ...`: standing in for flock replaces it whole.
	cli := `#!/bin/sh
echo "cli $*" >>` + calls + `
case "$*" in
  *"clusters list"*) echo '` + clusterList + `' ;;
  *"service-accounts create"*) name=${*##*--name=}; echo "Created ServiceAccount $name (id sa-$name)"; echo "hydra_client_id: client-$name"; echo "client_secret: stand-in" ;;
esac
`
	helm := "#!/bin/sh\n" + prefix + `echo "${cluster}helm $*" >>` + calls + "\n"
	for name, body := range map[string]string{"kubectl": kubectl, "flock": cli, "helm": helm, "curl": "#!/bin/sh\n"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("bash", "../../../dev/cluster/bootstrap.sh")
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"DEV_CLUSTER_STATE_DIR="+dir, "DEV_CLUSTER_KUBECONFIG="+filepath.Join(dir, "none"),
		"DEV_WORKLOAD_CLUSTERS="+workloads, "BOOTSTRAP_APPLY=true")
	out, err := cmd.CombinedOutput()
	log, _ := os.ReadFile(calls)
	return string(out), string(log), err
}

// The Platform of a multi-cluster installation runs no workload controllers, so some of the
// Deployments the bootstrap restarts are not there. It must go on to the permission catalogs.
func TestBootstrapRestartsOnlyTheDeploymentsTheClusterRuns(t *testing.T) {
	// Act
	out, calls, err := runBootstrap(t, "build-controller", "orchestrator", "database-backup-credentials")

	// Assert
	if err != nil || !strings.Contains(out, "==> done") {
		t.Fatalf("bootstrap: %v\n%s", err, out)
	}
	for _, name := range []string{"build-controller", "orchestrator", "database-backup-credentials"} {
		if strings.Contains(calls, "rollout restart deploy/"+name+"\n") {
			t.Errorf("restarted %s, which the cluster does not run", name)
		}
		if !strings.Contains(out, name+" is not installed here") {
			t.Errorf("skipping %s must be said:\n%s", name, out)
		}
	}
	if !strings.Contains(calls, "-n build rollout restart deploy/build-admin\n") {
		t.Errorf("build-admin was not restarted:\n%s", calls)
	}
}

// With every Deployment present (the dev stack), all are restarted as before.
func TestBootstrapRestartsEveryDeploymentOfASingleCluster(t *testing.T) {
	// Act
	out, calls, err := runBootstrap(t)

	// Assert
	if err != nil {
		t.Fatalf("bootstrap: %v\n%s", err, out)
	}
	for _, want := range []string{"-n build rollout restart deploy/build-controller\n", "-n paas-system rollout restart deploy/orchestrator\n"} {
		if !strings.Contains(calls, want) {
			t.Errorf("missing %q:\n%s", want, calls)
		}
	}
}

// Each workload cluster's trigger dispatcher is its own ServiceAccount (one Hydra client per
// cluster) in the service group `function`, which the pubsub subscriber role is granted to. Its
// Deployment is not named after its release, and its client id sits under `dispatcher.`.
func TestBootstrapGivesEachWorkloadDispatcherItsOwnClient(t *testing.T) {
	// Act: the Platform of a multi-cluster installation runs no dispatcher.
	out, calls, err := runBootstrapWith(t, "w1 w2", "function-trigger-dispatcher")

	// Assert
	if err != nil || !strings.Contains(out, "==> done") {
		t.Fatalf("bootstrap: %v\n%s", err, out)
	}
	for _, id := range []string{"w1", "w2"} {
		name := "function-trigger-dispatcher-" + id
		for _, want := range []string{
			"service-accounts create --name=" + name + "\n",
			"trusted-system-services register --service-account=sa-" + name + " --service-group=function\n",
			"[" + id + "] helm upgrade function ",
			"--set-string dispatcher.hydra.clientID=client-" + name,
			"[" + id + "] -n function rollout restart deploy/function-trigger-dispatcher\n",
			"[" + id + "] -n function create secret generic function-trigger-dispatcher-hydra-client ",
		} {
			if !strings.Contains(calls, want) {
				t.Errorf("%s: missing %q:\n%s", id, want, calls)
			}
		}
	}
	// The Platform gets no dispatcher account of its own, and no Secret for one.
	if strings.Contains(calls, "--name=function-trigger-dispatcher\n") || strings.Contains(calls, "\n-n function create secret generic function-trigger-dispatcher-hydra-client ") {
		t.Errorf("the Platform runs no dispatcher, yet one was registered for it:\n%s", calls)
	}
	if !strings.Contains(calls, "--name=function-service\n") {
		t.Errorf("function-admin's account is gone:\n%s", calls)
	}
}

// One cluster running everything (the dev stack) keeps its dispatcher's account.
func TestBootstrapRegistersTheDispatcherOfASingleCluster(t *testing.T) {
	_, calls, err := runBootstrap(t)

	if err != nil {
		t.Fatal(err)
	}
	want := "register --service-account=sa-function-trigger-dispatcher --service-name=function-trigger-dispatcher --service-group=function\n"
	if !strings.Contains(calls, want) {
		t.Errorf("missing %q:\n%s", want, calls)
	}
}

// The dev stack records the acceptance check of a STANDBY cluster itself and activates it. Another
// installation can leave that to its operator.
func TestBootstrapActivatesStandbyClustersUnlessToldNotTo(t *testing.T) {
	for name, tc := range map[string]struct {
		activate string
		want     bool
	}{
		"dev stack":            {activate: "", want: true},
		"left to the operator": {activate: "0", want: false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			t.Setenv("STUB_CLUSTER_STATE", "STANDBY")
			t.Setenv("DEV_ACTIVATE_CLUSTERS", tc.activate)

			// Act
			out, calls, err := runBootstrapWith(t, "w1")

			// Assert
			if err != nil {
				t.Fatalf("bootstrap: %v\n%s", err, out)
			}
			for _, call := range []string{"clusters record-verification w1", "clusters set-state w1 ACTIVE"} {
				if got := strings.Contains(calls, call); got != tc.want {
					t.Errorf("called %q = %v, want %v:\n%s", call, got, tc.want, calls)
				}
			}
		})
	}
}

// On the test installation the operator checks a workload cluster before it takes Projects
// (README, "Order of a full run"), so `wire.sh bootstrap` must not activate it.
func TestWireBootstrapLeavesActivationToTheOperator(t *testing.T) {
	// Arrange: wire.sh's step against a stand-in bootstrap.sh that reports what it was given.
	dir := t.TempDir()
	stub := filepath.Join(dir, "deploy", "dev", "cluster", "bootstrap.sh")
	if err := os.MkdirAll(filepath.Dir(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stub, []byte("#!/bin/sh\necho \"activate=$DEV_ACTIVATE_CLUSTERS\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := `. ./wire.sh; REPO=$1 STATE=$1/state IDS=w1; merge_bootstrap() { :; }; step_bootstrap`

	// Act
	out, err := exec.Command("bash", "-c", script, "bash", dir).CombinedOutput()

	// Assert
	if err != nil || !strings.Contains(string(out), "activate=0\n") {
		t.Fatalf("wire.sh bootstrap: %v, want activate=0:\n%s", err, out)
	}
}
