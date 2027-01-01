package backupreplicatorchart

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// rcloneStub records the source of every copy and exits with the code the test gives that
// bucket (STUB_<bucket with - as _>), 0 otherwise. rclone 1.76.1 exits 3 for a bucket that
// does not exist and 1 for a refused key (checked against SeaweedFS).
const rcloneStub = `#!/bin/sh
[ "$1" = obscure ] && { echo obscured; exit 0; }
echo "$2" >>"$STUB_LOG"
name="${2#src:}"
eval "exit \${STUB_$(echo "$name" | tr - _):-0}"
`

// runScript runs the rendered replication script against the stub and returns the sources
// it tried to copy and whether the Job would succeed.
func runScript(t *testing.T, exits map[string]string) (string, bool) {
	t.Helper()
	o, _, err := render(t, strings.Replace(goodValues, "[sys-database-backups, sys-audit-archive]",
		"[sys-database-backups, postgres-backups]", 1))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "rclone"), []byte(rcloneStub), 0o700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "copied")
	cmd := exec.Command("/bin/sh", "-ec", o.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Args[0])
	cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "STUB_LOG=" + log, "ENCRYPTION_KEY=k"}
	for bucket, code := range exits {
		cmd.Env = append(cmd.Env, "STUB_"+strings.ReplaceAll(bucket, "-", "_")+"="+code)
	}
	out, err := cmd.CombinedOutput()
	copied, readErr := os.ReadFile(log)
	if readErr != nil {
		t.Fatalf("nothing was copied: %v\n%s", readErr, out)
	}
	return string(copied), err == nil
}

// A missing source bucket means the backups are lost or the values are wrong: the run fails, and
// the buckets after it are still copied.
func TestAFailedCopyDoesNotStopTheOthersAndFailsTheRun(t *testing.T) {
	for _, code := range []string{"1", "3"} {
		copied, ok := runScript(t, map[string]string{"sys-database-backups": code})

		if !strings.Contains(copied, "src:postgres-backups") {
			t.Errorf("exit %s: the buckets after a failed one must still be copied, got %q", code, copied)
		}
		if ok {
			t.Errorf("exit %s: a failed copy must fail the run", code)
		}
	}
}

func TestARunWithNoFailureSucceeds(t *testing.T) {
	if _, ok := runScript(t, nil); !ok {
		t.Error("the run must succeed when every copy does")
	}
}
