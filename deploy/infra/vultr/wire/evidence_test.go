package wire_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// evidenceRun is `wire.sh evidence` against a stub kubectl and ssh that record their arguments.
type evidenceRun struct {
	t    *testing.T
	dir  string
	env  []string
	jwt  string
	pass string
}

func newEvidenceRun(t *testing.T) evidenceRun {
	t.Helper()
	// so that the test cache sees edits (render() explains)
	for _, f := range []string{"wire.sh", "evidence.sh", "lib.sh"} {
		mustRead(t, f)
	}
	dir := t.TempDir()
	r := evidenceRun{t: t, dir: dir, jwt: "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJ4In0.c2lnbmF0dXJl", pass: "hunter2-db-password"}
	write := func(name, content string, mode os.FileMode) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("outputs.json", `{"platform_domain":{"value":"mc.example.com"},"workload_cluster_ids":{"value":["w1"]},
"nodes":{"value":{"platform":{"role":"platform","arch":"amd64"},"w1":{"role":"workload","arch":"amd64"},
"bare":{"role":"workload","arch":"amd64","bare":true}}}}`, 0o600)
	write("state/kubeconfig-platform", "", 0o600)
	write("state/kubeconfig-w1", "", 0o600)
	write("pods.json", `{"kind":"List","items":[{"metadata":{"namespace":"iam","name":"iam-1",
"annotations":{"kubectl.kubernetes.io/last-applied-configuration":"`+r.pass+`"}},
"spec":{"automountServiceAccountToken":false,"volumes":[{"name":"v","secret":{"secretName":"s"}}],"initContainers":[{"name":"migrate","command":["sh","-c","curl -H \"Authorization: Bearer ${3}\" -d \"token=${4}\" \"https://hooks.slack.com/services/T0/B0/x\""]}],"containers":[{"name":"iam","env":[{"name":"DB_PASSWORD","value":"`+r.pass+`"}]}]},
"status":{"containerStatuses":[{"name":"iam","restartCount":2}]}}]}`, 0o600)
	write("logs.txt", "token="+r.pass+"\nAuthorization: Bearer "+r.jwt+"\ndsn postgres://app:"+r.pass+"@db:5432/x\n"+
		"-----BEGIN PRIVATE KEY-----\nMIIEsecretkeybytes\n-----END PRIVATE KEY-----\n"+
		`{"key":"-----BEGIN EC PRIVATE KEY-----\nMHcsecretkeybytes\n-----END EC PRIVATE KEY-----"}`+"\nafter the keys\n", 0o600)
	write("bin/kubectl", `#!/bin/bash
echo "$*" >>`+dir+`/kubectl.log
[ ! -e `+dir+`/down-"${2##*/kubeconfig-}" ] || { echo "connection refused" >&2; exit 1; }
case "$*" in
  *" get pods -A -o json"*) cat `+dir+`/pods.json ;;
  *" get crd -o name"*) echo customresourcedefinition.apiextensions.k8s.io/configrevisions.paas.dev ;;
  *" get configrevisions.paas.dev -A -o json"*) cat `+dir+`/crs.json ;;
  *" get --raw "*) echo '{"status":"success"}' ;;
  *" logs "*) cat `+dir+`/logs.txt ;;
  *) echo "ok $*" ;;
esac
`, 0o700)
	write("ssh", "#!/bin/sh\necho \"$*\" >>"+dir+"/ssh.log\necho \"cloud-init token="+r.pass+"\"\n", 0o700)
	write("crs.json", `{"items":[{"kind":"ConfigRevision","spec":{"configName":"api","data":{"FEATURE":"`+r.pass+`"}}}]}`, 0o600)
	r.env = append(os.Environ(),
		"PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"),
		"MINERVA_MC_OUTPUTS="+filepath.Join(dir, "outputs.json"),
		"MINERVA_MC_SSH="+filepath.Join(dir, "ssh"),
		"MINERVA_MC_STATE="+filepath.Join(dir, "state"),
	)
	return r
}

func (r evidenceRun) run(args ...string) (string, error) {
	cmd := exec.Command("bash", append([]string{"./wire.sh", "evidence"}, args...)...)
	cmd.Env = r.env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// collected returns every saved file by its path below the one evidence directory.
func (r evidenceRun) collected() map[string]string {
	r.t.Helper()
	roots, err := filepath.Glob(filepath.Join(r.dir, "state", "evidence", "*"))
	if err != nil || len(roots) != 1 {
		r.t.Fatalf("evidence directories = %v, %v", roots, err)
	}
	files := map[string]string{}
	err = filepath.WalkDir(roots[0], func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode().Perm() != 0o600 {
			r.t.Errorf("%s has mode %v, want 0600", path, info.Mode().Perm())
		}
		b, err := os.ReadFile(path)
		files[strings.TrimPrefix(path, roots[0]+"/")] = string(b)
		return err
	})
	if err != nil {
		r.t.Fatal(err)
	}
	return files
}

func TestEvidenceStepSavesEveryClustersLogsResourcesAndNodeLogs(t *testing.T) {
	// Arrange
	r := newEvidenceRun(t)

	// Act
	out, err := r.run()

	// Assert
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	files := r.collected()
	for _, name := range []string{
		"platform/pods.json", "platform/events.txt", "platform/resources.txt",
		"platform/logs/iam/iam-1.iam.log", "platform/logs/iam/iam-1.iam.previous.log",
		"platform/logs/iam/iam-1.migrate.log",
		"platform/prometheus/up.json", "platform/prometheus/ALERTS.json",
		"platform/node/cloud-init-output.log", "platform/node/k3s.log",
		"w1/pods.json", "bare/node/cloud-init-output.log",
	} {
		if _, ok := files[name]; !ok {
			t.Errorf("missing %s", name)
		}
	}
	if _, ok := files["platform/logs/iam/iam-1.migrate.previous.log"]; ok {
		t.Error("a container that never restarted has no previous log")
	}
}

func TestEvidenceStepKeepsNoSecretValues(t *testing.T) {
	// Arrange
	r := newEvidenceRun(t)

	// Act
	out, err := r.run()

	// Assert
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	files := r.collected()
	for name, body := range files {
		for _, secret := range []string{r.pass, r.jwt, "secretkeybytes"} {
			if strings.Contains(body, secret) {
				t.Errorf("%s keeps %q:\n%s", name, secret, body)
			}
		}
	}
	if !json.Valid([]byte(files["platform/pods.json"])) {
		t.Errorf("redaction broke the JSON:\n%s", files["platform/pods.json"])
	}
	if !strings.Contains(files["platform/logs/iam/iam-1.iam.log"], "after the keys") {
		t.Error("redacting a key must not swallow the rest of the log")
	}
	calls := mustRead(t, filepath.Join(r.dir, "kubectl.log"))
	if !strings.Contains(files["platform/custom/configrevisions.paas.dev.json"], "FEATURE") {
		t.Error("the keys of a ConfigRevision must stay")
	}
	for _, kind := range []string{"secret", "configmap"} {
		if strings.Contains(calls, kind) {
			t.Errorf("kubectl asked for %ss:\n%s", kind, calls)
		}
	}
}

func TestEvidenceStepGoesOnPastAnUnreachableClusterAndFailsAtTheEnd(t *testing.T) {
	// Arrange
	r := newEvidenceRun(t)
	if err := os.WriteFile(filepath.Join(r.dir, "down-platform"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	out, err := r.run()

	// Assert
	if err == nil {
		t.Fatalf("a partial collection must not look complete:\n%s", out)
	}
	files := r.collected()
	if _, ok := files["w1/logs/iam/iam-1.iam.log"]; !ok {
		t.Error("w1 was not collected after the Platform failed")
	}
	if !strings.Contains(files["errors.txt"], "platform") {
		t.Errorf("errors.txt = %q", files["errors.txt"])
	}
}

func TestEvidenceStepTakesOnlyTheNamedClustersAndRefusesUnknownOnes(t *testing.T) {
	// Arrange
	r := newEvidenceRun(t)

	// Act
	out, err := r.run("w1")

	// Assert
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, ok := r.collected()["platform/pods.json"]; ok {
		t.Error("only w1 was asked for")
	}
	if out, err := r.run("w9"); err == nil || !strings.Contains(out, "w9") {
		t.Errorf("unknown cluster: %v\n%s", err, out)
	}
}

func TestEvidenceStepOfTheCombinedLayoutTakesEveryServersLogsAndTheClusterOnce(t *testing.T) {
	// Arrange
	r := newEvidenceRun(t)
	outputs := `{"platform_domain":{"value":"mc.example.com"},"layout":{"value":"combined"},"workload_cluster_ids":{"value":[]},
"servers":{"value":[{"name":"n1","ssh":"ubuntu@203.0.113.1","private_ip":"10.0.0.1"},
{"name":"n2","ssh":"ubuntu@203.0.113.2","private_ip":"10.0.0.2"},{"name":"n3","ssh":"ubuntu@203.0.113.3","private_ip":"10.0.0.3"}]},
"nodes":{"value":{"platform":{"role":"platform","arch":"amd64"}}}}`
	if err := os.WriteFile(filepath.Join(r.dir, "outputs.json"), []byte(outputs), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	out, err := r.run()

	// Assert
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	files := r.collected()
	for _, name := range []string{
		"platform/node/n1/k3s.log", "platform/node/n2/k3s.log", "platform/node/n3/cloud-init-output.log",
		"platform/pods.json", "platform/logs/iam/iam-1.iam.log", "platform/prometheus/up.json",
	} {
		if _, ok := files[name]; !ok {
			t.Errorf("missing %s", name)
		}
	}
	if calls := mustRead(t, filepath.Join(r.dir, "ssh.log")); strings.Contains(calls, "platform ") {
		t.Errorf("the cluster's id is no server:\n%s", calls)
	}
	if n := strings.Count(mustRead(t, filepath.Join(r.dir, "kubectl.log")), " get events -A"); n != 1 {
		t.Errorf("the cluster was collected %d times, want once", n)
	}
}
