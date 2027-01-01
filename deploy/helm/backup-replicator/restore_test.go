package backupreplicatorchart

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const restoreValues = goodValues + `
restore:
  enabled: true
  writeCredentialsSecret: backup-restore-target
  paths: [sys-database-backups/project-1]
`

func renderRestore(t *testing.T, values string) (string, error) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(f, []byte(values), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("helm", "template", "r", ".", "-n", "paas-storage", "-f", f, "--show-only", "templates/restore-job.yaml").CombinedOutput()
	return string(out), err
}

// A key limited to the bucket may not create it, and rclone otherwise tries to before each upload:
// nothing is replicated (found in the R-06 drill).
func TestReplicationNeedsNoRightToCreateTheBucket(t *testing.T) {
	_, out, err := render(t, goodValues)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`RCLONE_CONFIG_REMOTE_NO_CHECK_BUCKET\s+value: "true"`).MatchString(out) {
		t.Error("rclone would create the destination bucket")
	}
}

func TestRestoreJobIsNotPartOfAnInstallation(t *testing.T) {
	_, out, err := render(t, goodValues)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "kind: Job\n") {
		t.Error("the restore Job is rendered without restore.enabled")
	}
}

func TestRestoreJobCopiesBackOnlyTheNamedPathsAndRewritesThem(t *testing.T) {
	out, err := renderRestore(t, restoreValues)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	// An object whose data is lost can still have its entry, with the same size and time.
	want := `rclone copy "crypt:platform/sys-database-backups/project-1" "src:sys-database-backups/project-1" --ignore-times`
	if !strings.Contains(out, want) {
		t.Errorf("want %q in\n%s", want, out)
	}
	for _, bad := range []string{"rclone sync", "rclone delete", "backup-replicator-source"} {
		if strings.Contains(out, bad) {
			t.Errorf("%q in the restore Job", bad)
		}
	}
	if !strings.Contains(out, "backup-restore-target") || !strings.Contains(out, "backup-replicator-destination") {
		t.Error("the Job must write with restore.writeCredentialsSecret and read with the destination's")
	}
}

func TestRestoreJobTakesASeparateReadKey(t *testing.T) {
	out, err := renderRestore(t, restoreValues+"  readCredentialsSecret: replica-reader\n")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, `name: "replica-reader"`) || strings.Contains(out, "backup-replicator-destination") {
		t.Errorf("the replica is not read with readCredentialsSecret:\n%s", out)
	}
}

func TestRestoreJobRequiresItsSettings(t *testing.T) {
	for name, values := range map[string]string{
		"writeCredentialsSecret": strings.Replace(restoreValues, "writeCredentialsSecret: backup-restore-target", "", 1),
		"paths":                  strings.Replace(restoreValues, "[sys-database-backups/project-1]", "[]", 1),
	} {
		if out, err := renderRestore(t, values); err == nil || !strings.Contains(out, "restore."+name+" is required") {
			t.Errorf("without %s: %v\n%s", name, err, out)
		}
	}
}

// AWS refuses a request signed for another region than the bucket's. The restore Job reads the same bucket.
func TestReplicaIsSignedForItsBucketsRegion(t *testing.T) {
	want := regexp.MustCompile(`RCLONE_CONFIG_REMOTE_REGION\s+value: "ap-northeast-1"`)
	values := goodValues + "  region: ap-northeast-1\n"
	_, cron, err := render(t, values)
	if err != nil {
		t.Fatal(err)
	}
	if !want.MatchString(cron) {
		t.Error("the region does not reach the replicator")
	}
	job, err := renderRestore(t, values+"restore: {enabled: true, paths: [sys-database-backups], writeCredentialsSecret: w}\n")
	if err != nil {
		t.Fatalf("%v\n%s", err, job)
	}
	if !want.MatchString(job) {
		t.Error("the region does not reach the restore Job")
	}
	if _, without, _ := render(t, goodValues); strings.Contains(without, "RCLONE_CONFIG_REMOTE_REGION") {
		t.Error("no region is set, yet one is passed")
	}
}

// An audit archive's replica is named after the Project and its Bucket, not after the physical
// bucket it goes back to.
func TestRestoreJobWritesToAnotherBucketWhenToldTo(t *testing.T) {
	out, err := renderRestore(t, strings.Replace(restoreValues, "[sys-database-backups/project-1]", `["audit-archive/p1/logs=bkt-1"]`, 1))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := `rclone copy "crypt:platform/audit-archive/p1/logs" "src:bkt-1" --ignore-times`
	if !strings.Contains(out, want) {
		t.Errorf("want %q in\n%s", want, out)
	}
}
