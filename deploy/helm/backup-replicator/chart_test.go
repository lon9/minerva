// Package backupreplicatorchart guards the daily off-cluster replication of the
// in-cluster backups (OPS-03, ADR-0137): tenant DB backups and the audit archive are
// encrypted, copied (never mirrored, so a deletion in the cluster cannot propagate) to a
// bucket outside the cluster, and no credential is in the chart.
package backupreplicatorchart

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const goodValues = `
clusterName: platform
source:
  endpointURL: http://seaweedfs-s3.paas-storage.svc:8333
  credentialsSecret: backup-replicator-source
  buckets: [sys-database-backups, sys-audit-archive]
destination:
  endpointURL: https://backup.example.com
  bucket: minerva-replica
  credentialsSecret: backup-replicator-destination
`

type container struct {
	Args            []string `yaml:"args"`
	SecurityContext struct {
		ReadOnlyRootFilesystem   bool `yaml:"readOnlyRootFilesystem"`
		AllowPrivilegeEscalation bool `yaml:"allowPrivilegeEscalation"`
	} `yaml:"securityContext"`
}

type obj struct {
	Kind string `yaml:"kind"`
	Spec struct {
		Schedule          string `yaml:"schedule"`
		ConcurrencyPolicy string `yaml:"concurrencyPolicy"`
		JobTemplate       struct {
			Spec struct {
				Template struct {
					Spec struct {
						Containers []container `yaml:"containers"`
					} `yaml:"spec"`
				} `yaml:"template"`
			} `yaml:"spec"`
		} `yaml:"jobTemplate"`
	} `yaml:"spec"`
}

func render(t *testing.T, values string) (obj, string, error) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(f, []byte(values), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("helm", "template", "r", ".", "-n", "paas-storage", "-f", f).CombinedOutput()
	if err != nil {
		return obj{}, string(out), err
	}
	for _, doc := range strings.Split(string(out), "\n---") {
		var o obj
		if err := yaml.Unmarshal([]byte(doc), &o); err != nil {
			t.Fatal(err)
		}
		if o.Kind == "CronJob" {
			return o, string(out), nil
		}
	}
	t.Fatalf("no CronJob in output:\n%s", out)
	return obj{}, "", nil
}

func TestReplicationCopiesEveryBucketAndNeverMirrors(t *testing.T) {
	o, _, err := render(t, goodValues)
	if err != nil {
		t.Fatal(err)
	}
	cs := o.Spec.JobTemplate.Spec.Template.Spec.Containers
	if len(cs) != 1 {
		t.Fatalf("want one container, got %d", len(cs))
	}
	script := strings.Join(cs[0].Args, " ")
	for _, b := range []string{"sys-database-backups", "sys-audit-archive"} {
		if !strings.Contains(script, "src:"+b) {
			t.Errorf("bucket %s must be copied from the source remote", b)
		}
	}
	if strings.Contains(script, "rclone sync") || strings.Contains(script, "rclone move") || strings.Contains(script, "rclone delete") {
		t.Error("replication must only copy: a deletion in the cluster must not reach the replica")
	}
	if !cs[0].SecurityContext.ReadOnlyRootFilesystem || cs[0].SecurityContext.AllowPrivilegeEscalation {
		t.Error("the container must have a read-only root filesystem and no privilege escalation")
	}
}

func TestReplicaIsEncryptedAndKeyedByClusterName(t *testing.T) {
	_, out, err := render(t, goodValues)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"RCLONE_CONFIG_CRYPT_TYPE", "ENCRYPTION_KEY", "crypt:platform/"} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart must contain %q", want)
		}
	}
}

func TestReplicationIsDailyAndNeverOverlaps(t *testing.T) {
	o, _, err := render(t, goodValues)
	if err != nil {
		t.Fatal(err)
	}
	if o.Spec.Schedule != "30 2 * * *" {
		t.Errorf("schedule = %q, want daily (ADR-0137: replica RPO 24h)", o.Spec.Schedule)
	}
	if o.Spec.ConcurrencyPolicy != "Forbid" {
		t.Errorf("concurrencyPolicy = %q, want Forbid", o.Spec.ConcurrencyPolicy)
	}
}

func TestReplicationRequiresItsEndpointsAndBuckets(t *testing.T) {
	for _, drop := range []string{"clusterName", "endpointURL", "bucket", "credentialsSecret", "buckets"} {
		var kept []string
		for _, l := range strings.Split(goodValues, "\n") {
			if !strings.Contains(l, drop+":") {
				kept = append(kept, l)
			}
		}
		if _, _, err := render(t, strings.Join(kept, "\n")); err == nil {
			t.Errorf("rendering without %s must fail", drop)
		}
	}
}

func TestChartCarriesNoCredential(t *testing.T) {
	_, out, err := render(t, goodValues)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "kind: Secret") {
		t.Error("the chart must not create a Secret; keys are supplied out of band")
	}
}

const auditArchiveValues = goodValues + `
auditArchives:
  enabled: true
  internalURL: http://traefik-internal.traefik.svc.cluster.local:8001
  hydra:
    tokenURL: http://hydra-public.hydra.svc.cluster.local:4444/oauth2/token
    clientID: replicator-client
    clientSecretRef: {name: backup-replicator-hydra-client, key: secret}
`

func TestAuditArchivesAreOffUnlessEnabled(t *testing.T) {
	_, out, err := render(t, goodValues)
	if err != nil {
		t.Fatal(err)
	}
	for _, unwanted := range []string{"ListArchiveBuckets", "GetBucketReadCredentials", "HYDRA_CLIENT_SECRET"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("%q must not be rendered when auditArchives is disabled", unwanted)
		}
	}
}

func TestAuditArchivesAreListedThenReadWithPerBucketCredentialsAndKeptByProject(t *testing.T) {
	o, out, err := render(t, auditArchiveValues)
	if err != nil {
		t.Fatal(err)
	}
	script := strings.Join(o.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Args, " ")
	for _, want := range []string{
		"AuditPlatformAdminService/ListArchiveBuckets",
		"StoragePlatformAdminService/GetBucketReadCredentials",
		"crypt:platform/audit-archive/",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script must contain %q", want)
		}
	}
	if strings.Contains(script, "rclone sync") || strings.Contains(script, "rclone delete") {
		t.Error("audit archives are copied, never mirrored")
	}
	if !strings.Contains(out, "secretKeyRef") || !strings.Contains(out, "backup-replicator-hydra-client") {
		t.Error("the Hydra client secret must come from a Secret reference")
	}
	if strings.Contains(out, "replicator-client-secret-literal") {
		t.Error("no literal secret")
	}
}

func TestAuditArchivesRequireTheirSettingsWhenEnabled(t *testing.T) {
	for _, drop := range []string{"internalURL", "tokenURL", "clientID", "clientSecretRef"} {
		var kept []string
		for _, l := range strings.Split(auditArchiveValues, "\n") {
			if !strings.Contains(l, drop+":") {
				kept = append(kept, l)
			}
		}
		if _, _, err := render(t, strings.Join(kept, "\n")); err == nil {
			t.Errorf("rendering with auditArchives enabled but without %s must fail", drop)
		}
	}
}
