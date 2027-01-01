package wire_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// rerunStandIns is an installation as bootstrap.sh left it, for running it again: the CLI finds
// every ServiceAccount already there (so shows no secret), every Secret is set, and `helm get
// values` answers from releases/<release>.json, or "[<id>] <release>.json" in a workload cluster.
type rerunStandIns struct {
	t   *testing.T
	dir string
}

const workloadID = "w1"

func newRerunStandIns(t *testing.T) rerunStandIns {
	t.Helper()
	s := rerunStandIns{t: t, dir: t.TempDir()}
	for _, d := range []string{"bin", "releases"} {
		if err := os.Mkdir(filepath.Join(s.dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(s.dir, "kubeconfig-"+workloadID), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(s.dir, "calls")
	prefix := `case ${KUBECONFIG##*/} in kubeconfig-*) cluster="[${KUBECONFIG##*kubeconfig-}] " ;; *) cluster= ;; esac
`
	// A Secret holds "set" except registry's copy of a client, which holds its client id.
	s.script("kubectl", prefix+`echo "$cluster$*" >>`+calls+`
case "$*" in
  *"get secret registry-hydra-client"*) printf client-registry-service | base64 ;;
  *"get secret backup-replicator-hydra-client"*) printf client-backup-replicator | base64 ;;
  *"get secret "*) printf set | base64 ;;
  *"get deployment "*) echo deployment.apps/found ;;
  *"apply -f -"*) cat >/dev/null ;;
esac
`)
	s.script("flock", `echo "cli $*" >>`+calls+`
case "$*" in
  *"clusters list"*) echo '[{"clusterId":"`+workloadID+`","state":"ACTIVE"}]' ;;
  *"service-accounts create"*) name=${*##*--name=}; echo "ServiceAccount $name already exists (id sa-$name)"; echo "hydra_client_id: client-$name" ;;
  *"service-accounts rotate-secret"*) name=${*##*rotate-secret sa-}; echo "hydra_client_id: client-$name"; echo "client_secret: rotated" ;;
esac
`)
	s.script("helm", prefix+`echo "${cluster}helm $*" >>`+calls+`
if [ "$1 $2" = "get values" ]; then
  [ ! -f `+s.dir+`/helm-broken ] || { echo "Error: Kubernetes cluster unreachable" >&2; exit 1; }
  file="`+s.dir+`/releases/$cluster$3.json"
  [ -f "$file" ] || { echo "Error: release: not found" >&2; exit 1; }
  cat "$file"
fi
`)
	s.script("curl", "")
	return s
}

func (s rerunStandIns) script(name, body string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.dir, "bin", name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		s.t.Fatal(err)
	}
}

// run executes bootstrap.sh and returns its output and the calls of this run only.
func (s rerunStandIns) run() (string, string, error) {
	s.t.Helper()
	calls := filepath.Join(s.dir, "calls")
	if err := os.RemoveAll(calls); err != nil {
		s.t.Fatal(err)
	}
	cmd := exec.Command("bash", "../../../dev/cluster/bootstrap.sh")
	cmd.Env = append(os.Environ(), "PATH="+filepath.Join(s.dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"),
		"DEV_CLUSTER_STATE_DIR="+s.dir, "DEV_CLUSTER_KUBECONFIG="+filepath.Join(s.dir, "none"),
		"DEV_WORKLOAD_CLUSTERS="+workloadID, "BOOTSTRAP_APPLY=true")
	out, err := cmd.CombinedOutput()
	log, _ := os.ReadFile(calls)
	return string(out), string(log), err
}

func (s rerunStandIns) overlayDir() string {
	return filepath.Join(s.dir, "stack-secrets", "overlays")
}

// overlays returns every values overlay under the state directory, keyed by relative path.
func (s rerunStandIns) overlays() map[string]string {
	s.t.Helper()
	got := map[string]string{}
	err := filepath.WalkDir(s.overlayDir(), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(s.overlayDir(), path)
		got[rel] = string(body)
		return err
	})
	if err != nil {
		s.t.Fatal(err)
	}
	return got
}

// releaseValues writes what `helm get values` answers once overlays were applied.
func (s rerunStandIns) releaseValues(overlays map[string]string) {
	s.t.Helper()
	releases := map[string]map[string]any{}
	for rel, body := range overlays {
		parts := strings.Split(filepath.ToSlash(rel), "/")
		key := parts[len(parts)-2]
		if parts[0] == "clusters" {
			key = "[" + parts[1] + "] " + key
		}
		var values map[string]any
		if err := yaml.Unmarshal([]byte(body), &values); err != nil {
			s.t.Fatal(err)
		}
		if releases[key] == nil {
			releases[key] = map[string]any{}
		}
		mergeValues(releases[key], values)
	}
	for key, values := range releases {
		body, err := json.Marshal(values)
		if err != nil {
			s.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(s.dir, "releases", key+".json"), body, 0o600); err != nil {
			s.t.Fatal(err)
		}
	}
}

func mergeValues(dst, src map[string]any) {
	for k, v := range src {
		inner, isMap := v.(map[string]any)
		existing, wasMap := dst[k].(map[string]any)
		if isMap && wasMap {
			mergeValues(existing, inner)
			continue
		}
		dst[k] = v
	}
}

// installed runs the bootstrap once against an installation with no overlays and no releases that
// hold a client id, then records what it applied.
func installed(t *testing.T) (rerunStandIns, map[string]string) {
	t.Helper()
	s := newRerunStandIns(t)
	if out, _, err := s.run(); err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	overlays := s.overlays()
	for _, want := range []string{"iam-admin/hydra-client.yaml", "function/hydra-client-dispatcher.yaml", "clusters/w1/build-controller/hydra-client.yaml"} {
		if _, ok := overlays[want]; !ok {
			t.Fatalf("first run wrote no %s: %v", want, overlays)
		}
	}
	s.releaseValues(overlays)
	return s, overlays
}

// Run from another machine, the operator's directory has no overlays. The client ids are in the
// releases, so no secret may be rotated: that would cut off every running service.
func TestBootstrapRerunWithoutLocalFilesRotatesNothing(t *testing.T) {
	s, first := installed(t)
	if err := os.RemoveAll(s.overlayDir()); err != nil {
		t.Fatal(err)
	}

	out, calls, err := s.run()

	if err != nil {
		t.Fatalf("rerun: %v\n%s", err, out)
	}
	if strings.Contains(calls, "rotate-secret") || strings.Contains(calls, "-hydra-client --from-file") {
		t.Errorf("a credential was replaced:\n%s", calls)
	}
	// The overlays come back: the next `stack.sh up` would otherwise drop the client ids.
	second := s.overlays()
	for path, want := range first {
		if second[path] != want {
			t.Errorf("%s = %q, want %q", path, second[path], want)
		}
	}
}

// A release that holds another client id does not vouch for the Secret in the cluster.
func TestBootstrapRotatesWhenNothingHoldsTheClientID(t *testing.T) {
	s, _ := installed(t)
	if err := os.RemoveAll(s.overlayDir()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "releases", "[w1] build-controller.json"), []byte(`{"hydra":{"clientID":"someone-else"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	out, calls, err := s.run()

	if err != nil {
		t.Fatalf("rerun: %v\n%s", err, out)
	}
	if got := strings.Count(calls, "service-accounts rotate-secret"); got != 1 {
		t.Errorf("rotations = %d, want only build-controller-w1's:\n%s", got, calls)
	}
	if !strings.Contains(calls, "service-accounts rotate-secret sa-build-controller-w1\n") {
		t.Errorf("build-controller-w1 was not rotated:\n%s", calls)
	}
}

// Not being able to read a release is not the same as it holding nothing.
func TestBootstrapStopsWhenAReleaseCannotBeRead(t *testing.T) {
	s, _ := installed(t)
	if err := os.RemoveAll(s.overlayDir()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "helm-broken"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	out, calls, err := s.run()

	if err == nil {
		t.Fatalf("the run went on:\n%s", out)
	}
	if strings.Contains(calls, "rotate-secret") {
		t.Errorf("rotated although the release was unreadable:\n%s", calls)
	}
	if !strings.Contains(out, "unreachable") {
		t.Errorf("output does not say why:\n%s", out)
	}
}
