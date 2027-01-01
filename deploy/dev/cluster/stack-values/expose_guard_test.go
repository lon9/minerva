package stackvalues

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// `stack.sh up` without DEV_WORKLOAD_CLUSTERS deletes platform-expose*.yaml, cutting every
// workload-only cluster off from the Platform (the Pods then fail with connection refused far
// from the cause). It must refuse while those Services exist, unless removal is asked for.

// runStackUp runs `stack.sh up` against a fake kubectl: `get -f` answers exposed, every other
// kubectl call fails so that nothing past the guard can touch a cluster, docker or the state
// directory. It returns the combined output and the exit error.
func runStackUp(t *testing.T, exposed bool, env ...string) (string, error) {
	t.Helper()
	for _, tool := range []string{"helm", "docker", "kind", "openssl"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("stack.sh needs %s", tool)
		}
	}
	bin := t.TempDir()
	getExit := "1"
	if exposed {
		getExit = "0"
	}
	fake := "#!/usr/bin/env bash\n" +
		"case \"$1\" in\n" +
		"  cluster-info) exit 0 ;;\n" +
		"  get) if [ \"$2\" = -f ]; then exit " + getExit + "; fi; exit 1 ;;\n" +
		"  -n) if [ \"$2\" = postgres ] && [ \"$3\" = get ]; then\n" +
		"        for p in $FAKE_POOLERS; do [ \"$p\" = \"$5\" ] && exit 0; done\n" +
		"      fi; exit 1 ;;\n" +
		"  *) exit 1 ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(bin, "kubectl"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "../stack.sh", "up")
	cmd.Env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"DEV_CLUSTER_STATE_DIR="+t.TempDir(),
		"DEV_WORKLOAD_CLUSTERS=", "DEV_REMOVE_PLATFORM_EXPOSE=")
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

const exposeGuardMessage = "DEV_WORKLOAD_CLUSTERS is unset"

func TestStackUpRefusesToRemoveThePlatformExposeWhileItExists(t *testing.T) {
	out, err := runStackUp(t, true)
	if err == nil {
		t.Fatalf("stack.sh up succeeded, want it to refuse:\n%s", out)
	}
	for _, want := range []string{exposeGuardMessage, "DEV_REMOVE_PLATFORM_EXPOSE=1"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestStackUpDoesNotRefuseWhenNothingIsExposed(t *testing.T) {
	out, _ := runStackUp(t, false)
	if strings.Contains(out, exposeGuardMessage) {
		t.Errorf("guard fired although nothing is exposed:\n%s", out)
	}
}

func TestStackUpDoesNotRefuseWhenWorkloadClustersAreSet(t *testing.T) {
	out, _ := runStackUp(t, true, "DEV_WORKLOAD_CLUSTERS=minerva-dev-wl2")
	if strings.Contains(out, exposeGuardMessage) {
		t.Errorf("guard fired although DEV_WORKLOAD_CLUSTERS is set:\n%s", out)
	}
}

func TestStackUpDoesNotRefuseWhenRemovalIsAskedFor(t *testing.T) {
	out, _ := runStackUp(t, true, "DEV_REMOVE_PLATFORM_EXPOSE=1")
	if strings.Contains(out, exposeGuardMessage) {
		t.Errorf("guard fired although removal was asked for:\n%s", out)
	}
}

// `stack.sh up` without DEV_PG_TX_POOLER / DEV_PG_POOLER removes the Poolers, while the DSN
// Secrets written by the earlier run still name them: every service then loses its database.
// It must refuse while a Pooler exists that this run would remove.

const poolerGuardMessage = "would remove the Postgres Pooler"

func TestStackUpRefusesToRemoveAPoolerItsEnvironmentDoesNotAsFor(t *testing.T) {
	cases := map[string]struct {
		env     []string
		poolers string
		refuse  bool
	}{
		"tx pooler exists, variable forgotten": {nil, "postgres-pooler-rw postgres-pooler-tx-rw", true},
		"session pooler exists, none asked":    {nil, "postgres-pooler-rw", true},
		"tx pooler asked for":                  {[]string{"DEV_PG_TX_POOLER=1"}, "postgres-pooler-rw postgres-pooler-tx-rw", false},
		"tx pooler dropped on purpose":         {[]string{"DEV_PG_POOLER=1", "DEV_REMOVE_PG_POOLER=1"}, "postgres-pooler-rw postgres-pooler-tx-rw", false},
		"no pooler exists":                     {nil, "", false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			out, err := runStackUp(t, false, append(c.env, "FAKE_POOLERS="+c.poolers)...)
			fired := strings.Contains(out, poolerGuardMessage)
			if fired != c.refuse {
				t.Fatalf("guard fired = %v, want %v:\n%s", fired, c.refuse, out)
			}
			if c.refuse && (err == nil || !strings.Contains(out, "DEV_REMOVE_PG_POOLER=1")) {
				t.Errorf("want a refusal naming DEV_REMOVE_PG_POOLER=1, err=%v:\n%s", err, out)
			}
		})
	}
}
