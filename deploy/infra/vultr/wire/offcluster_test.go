package wire_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The off-cluster replica (OPS-03): what `wire.sh bootstrap` adds when a destination is given. Every
// cluster call is a stub that records itself in $CALLS.

type offclusterRun struct {
	state, calls, creds string
}

func mkdirs(t *testing.T, path ...string) string {
	t.Helper()
	dir := filepath.Join(path...)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func newOffclusterRun(t *testing.T) offclusterRun {
	t.Helper()
	r := offclusterRun{state: t.TempDir()}
	r.calls = filepath.Join(r.state, "calls")
	r.creds = writeFile(t, r.state, "destination.env", "ACCESS_KEY_ID=dest-key\nACCESS_SECRET_KEY=dest/secret+1\n")
	writeFile(t, mkdirs(t, r.state, "bootstrap"), "seaweedfs.env",
		"S3_ACCESS_KEY=admin\nBACKUP_REPLICA_ACCESS_KEY=ro-key\nBACKUP_REPLICA_SECRET_KEY=ro-secret\n")
	return r
}

func (r offclusterRun) run(t *testing.T, env []string, call string) (string, error) {
	t.Helper()
	script := `set -euo pipefail
. ./wire.sh
STATE=$1 CALLS=$2 PD=mc.example.com
log() { echo "$*"; }; kc() { echo "$STATE/kc-$1"; }
rec() { echo "$*" >>"$CALLS"; }
k() { local id=$1; shift; rec "k $id $*"; [ -t 0 ] || cat >/dev/null; }
helm() { rec "helm $*"; }
ensure_namespaces() { rec "ns $*"; }
secret_field() { echo client-backup-replicator; }
` + call + ` </dev/null`
	cmd := exec.Command("bash", "-c", script, "bash", r.state, r.calls)
	cmd.Env = append(os.Environ(), append([]string{"MINERVA_BACKUP_CREDENTIALS_FILE=" + r.creds}, env...)...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

var destination = []string{"MINERVA_BACKUP_ENDPOINT=https://s3.backup.example", "MINERVA_BACKUP_BUCKET=replica"}

func (r offclusterRun) read(t *testing.T, path ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(append([]string{r.state}, path...)...))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func TestOffclusterDoesNothingWithoutADestination(t *testing.T) {
	r := newOffclusterRun(t)

	out, err := r.run(t, []string{"MINERVA_BACKUP_ENDPOINT="}, "prepare_offcluster; install_backup_replicator")

	if err != nil || r.read(t, "calls") != "" {
		t.Errorf("err = %v, calls:\n%s\n%s", err, r.read(t, "calls"), out)
	}
}

func TestOffclusterStopsBeforeAnyChangeOnAnIncompleteDestination(t *testing.T) {
	for name, breaks := range map[string]func(r offclusterRun) []string{
		"no bucket": func(offclusterRun) []string {
			return []string{"MINERVA_BACKUP_ENDPOINT=https://s3.backup.example", "MINERVA_BACKUP_BUCKET="}
		},
		"no secret key": func(r offclusterRun) []string {
			writeFile(t, r.state, "destination.env", "ACCESS_KEY_ID=dest-key\n")
			return destination
		},
		"no read-only source key": func(r offclusterRun) []string {
			writeFile(t, filepath.Join(r.state, "bootstrap"), "seaweedfs.env", "S3_ACCESS_KEY=admin\n")
			return destination
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newOffclusterRun(t)

			out, err := r.run(t, breaks(r), "prepare_offcluster")

			if err == nil || r.read(t, "calls") != "" {
				t.Errorf("err = %v, calls:\n%s\n%s", err, r.read(t, "calls"), out)
			}
		})
	}
}

func TestOffclusterMakesItsKeysOnceAndKeepsThem(t *testing.T) {
	r := newOffclusterRun(t)
	keys := []string{"audit-archive-signing.pem", "audit-archive-public.pem", "backup-encryption.key"}

	if out, err := r.run(t, destination, "prepare_offcluster"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	first := map[string]string{}
	for _, name := range keys {
		first[name] = r.read(t, "bootstrap", name)
		info, err := os.Stat(filepath.Join(r.state, "bootstrap", name))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v, %v; want mode 0600", name, info, err)
		}
	}
	if out, err := r.run(t, destination, "prepare_offcluster"); err != nil {
		t.Fatalf("second run: %v: %s", err, out)
	}
	for _, name := range keys {
		if got := r.read(t, "bootstrap", name); got != first[name] || got == "" {
			t.Errorf("%s changed on the second run: a new key makes what was written unreadable", name)
		}
	}
	if !strings.HasPrefix(first["audit-archive-public.pem"], "-----BEGIN PUBLIC KEY-----") {
		t.Errorf("public key = %q, want PKIX PEM", first["audit-archive-public.pem"])
	}
	calls := r.read(t, "calls")
	for _, want := range []string{
		"k platform create -n paas-storage secret generic backup-replicator-source",
		"k platform create -n paas-storage secret generic backup-replicator-destination",
		"k platform create -n audit secret generic audit-archive-signing-key",
		"k platform create -n audit configmap audit-archive-public-keys",
	} {
		if !strings.Contains(calls, want) {
			t.Errorf("missing %q in:\n%s", want, calls)
		}
	}
	for _, secret := range []string{"dest/secret+1", "ro-secret", strings.TrimSpace(first["backup-encryption.key"])} {
		if strings.Contains(calls, secret) {
			t.Errorf("a secret key is on a command line:\n%s", calls)
		}
	}
}

// The overlay is what turns the archive on, so the real chart must accept it on the base values.
func TestOffclusterOverlayTurnsTheAuditArchiveOn(t *testing.T) {
	r := newOffclusterRun(t)
	if out, err := r.run(t, destination, "prepare_offcluster"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	overlay := filepath.Join(r.state, "bootstrap", "stack-secrets", "overlays", "audit-admin", "archive.yaml")

	out, err := exec.Command("helm", "template", "audit-admin", "../../../helm/audit-admin", "--namespace", "audit",
		"-f", "../../../dev/cluster/stack-values/audit-admin.yaml", "-f", overlay).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, want := range []string{
		"name: audit-admin-archive",
		// Storage's tenant RPC is on the public entryPoint: on the internal one the MCP adapter answered 403.
		`value: "traefik.traefik.svc.cluster.local:8000"`,
		`value: "traefik-internal.traefik.svc.cluster.local:8001"`,
		`secretName: "audit-archive-signing-key"`,
		`name: "audit-archive-public-keys"`,
	} {
		if !strings.Contains(string(out), want) {
			t.Errorf("rendered chart lacks %q", want)
		}
	}
}

func TestOffclusterInstallsTheReplicatorAfterBootstrap(t *testing.T) {
	for name, c := range map[string]struct{ setup, source string }{
		"co-located":       {"", "http://seaweedfs-s3.paas-storage.svc:8333"},
		"separate Storage": {"MC_STORAGE_ID=storage; ", "https://s3.mc.example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newOffclusterRun(t)

			out, err := r.run(t, destination, c.setup+"install_backup_replicator")
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}

			values := filepath.Join(r.state, "work", "platform", "backup-replicator.yaml")
			want := "helm --kubeconfig " + r.state + "/kc-platform upgrade --install backup-replicator "
			if calls := r.read(t, "calls"); !strings.Contains(calls, want) || !strings.Contains(calls, "-n paas-storage -f "+values) {
				t.Errorf("calls:\n%s", calls)
			}
			rendered, err := exec.Command("helm", "template", "backup-replicator", "../../../helm/backup-replicator",
				"--namespace", "paas-storage", "-f", values).CombinedOutput()
			if err != nil {
				t.Fatalf("helm template: %v\n%s", err, rendered)
			}
			for _, want := range []string{
				c.source, "src:sys-database-backups", "src:postgres-backups", "client-backup-replicator",
				"ListArchiveBuckets", `key: "client-secret"`, "remote:replica",
			} {
				if !strings.Contains(string(rendered), want) {
					t.Errorf("rendered CronJob lacks %q", want)
				}
			}
		})
	}
}

// The internal entryPoint admits listed peers only, and a later values layer would replace the list.
func TestBaseValuesAdmitTheReplicatorToTheInternalEntryPoint(t *testing.T) {
	raw := mustRead(t, "../../../dev/cluster/stack-values/traefik.yaml")
	var values struct {
		NetworkPolicy struct {
			InternalFrom []map[string]any `yaml:"internalFrom"`
		} `yaml:"networkPolicy"`
	}
	if err := yaml.Unmarshal([]byte(raw), &values); err != nil {
		t.Fatal(err)
	}
	for _, peer := range values.NetworkPolicy.InternalFrom {
		b, _ := json.Marshal(peer)
		if strings.Contains(string(b), "paas-storage") && strings.Contains(string(b), `"app":"backup-replicator"`) {
			return
		}
	}
	t.Error("no internalFrom entry for app=backup-replicator in paas-storage")
}

// storage.sh runs against stubs; the S3 identities it would store are copied out.
func TestStorageAddsAReadOnlyReplicaKeyOnlyWhenAsked(t *testing.T) {
	for name, c := range map[string]struct {
		env  string
		want string
	}{
		"asked": {"SEAWEEDFS_REPLICA_KEY=1",
			"Read:sys-database-backups,List:sys-database-backups,Read:postgres-backups,List:postgres-backups"},
		"not asked": {"SEAWEEDFS_REPLICA_KEY=", ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			bin := mkdirs(t, dir, "bin")
			for file, body := range map[string]string{
				"kubectl": `#!/bin/sh
for a in "$@"; do case $a in --from-file=s3.json=*) cp "${a#--from-file=s3.json=}" ` + dir + `/s3.json ;; esac; done
case "$*" in *"apply -f -"*) cat >/dev/null ;; esac
`,
				"helm": "#!/bin/sh\n",
			} {
				if err := os.WriteFile(filepath.Join(bin, file), []byte(body), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("bash", "../../../dev/cluster/storage.sh")
			cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
				"DEV_CLUSTER_STATE_DIR="+dir, "DEV_CLUSTER_KUBECONFIG="+filepath.Join(dir, "none"), "SKIP_STORAGE_CELL=1", c.env)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("storage.sh: %v\n%s", err, out)
			}

			var s3 struct {
				Identities []struct {
					Name    string   `json:"name"`
					Actions []string `json:"actions"`
				} `json:"identities"`
			}
			if err := json.Unmarshal([]byte(mustRead(t, filepath.Join(dir, "s3.json"))), &s3); err != nil {
				t.Fatal(err)
			}
			got := ""
			for _, id := range s3.Identities {
				if id.Name == "backup-replicator" {
					got = strings.Join(id.Actions, ",")
				}
			}
			if got != c.want {
				t.Errorf("replica identity actions = %q, want %q", got, c.want)
			}
		})
	}
}

func TestBootstrapRegistersTheReplicatorOnlyWhenAskedAndKeepsItsSecret(t *testing.T) {
	s := newRerunStandIns(t)

	out, calls, err := s.run()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if strings.Contains(calls, "backup-replicator") {
		t.Errorf("registered without DEV_BACKUP_REPLICATOR:\n%s", calls)
	}

	t.Setenv("DEV_BACKUP_REPLICATOR", "1")
	out, calls, err = s.run()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, want := range []string{
		"service-accounts create --name=backup-replicator",
		"--service-name=backup-replicator --service-group=platform-automation",
	} {
		if !strings.Contains(calls, want) {
			t.Errorf("missing %q in:\n%s", want, calls)
		}
	}
	if strings.Contains(calls, "rotate-secret sa-backup-replicator") {
		t.Errorf("rotated a secret that was in place:\n%s", calls)
	}
}
