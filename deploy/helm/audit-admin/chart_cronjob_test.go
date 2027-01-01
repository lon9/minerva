package auditadminchart

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type cronJob struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Schedule                   string `yaml:"schedule"`
		ConcurrencyPolicy          string `yaml:"concurrencyPolicy"`
		SuccessfulJobsHistoryLimit *int   `yaml:"successfulJobsHistoryLimit"`
		JobTemplate                struct {
			Spec struct {
				BackoffLimit *int        `yaml:"backoffLimit"`
				Template     podTemplate `yaml:"template"`
			} `yaml:"spec"`
		} `yaml:"jobTemplate"`
	} `yaml:"spec"`
}

var archiveJobSets = map[string]string{
	"archiveJob.enabled":                  "true",
	"archiveJob.signingKeySecretRef.name": "audit-archive-signing",
	"archiveJob.signingKeySecretRef.key":  "signing-key.pem",
	"archive.storageAddr":                 "storage-admin.storage.svc.cluster.local:8102",
	"archive.iamPlatformAdminAddr":        "iam-admin.iam.svc.cluster.local:8083",
	"clickhouse.runtimeDsnSecretRef.name": "audit-clickhouse",
	"clickhouse.runtimeDsnSecretRef.key":  "runtime-dsn",
}

var pruneJobSets = map[string]string{
	"pruneJob.enabled":                          "true",
	"pruneJob.clickhousePruneDsnSecretRef.name": "audit-clickhouse",
	"pruneJob.clickhousePruneDsnSecretRef.key":  "prune-dsn",
}

func renderCronJob(t *testing.T, sets map[string]string, name string) cronJob {
	t.Helper()
	out, err := helmTemplate(sets)
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, doc := range strings.Split(out, "\n---") {
		var cj cronJob
		if err := yaml.Unmarshal([]byte(doc), &cj); err != nil {
			t.Fatalf("unmarshal %q: %v", doc, err)
		}
		if cj.Kind == "CronJob" && cj.Metadata.Name == name {
			return cj
		}
	}
	t.Fatalf("no CronJob %s rendered", name)
	return cronJob{}
}

func cronContainer(cj cronJob) container {
	return cj.Spec.JobTemplate.Spec.Template.Spec.Containers[0]
}

func archiveSets() map[string]string {
	return withSets(withHydra(archiveJobSets))
}

func withHydra(extra map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range hydraSets {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func TestCronJobsAreOffByDefault(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())

	// Assert
	if has(objs, "CronJob") {
		t.Error("archive and prune CronJobs must be opt-in: they need extra credentials")
	}
}

func TestArchiveCronJobRunsArchiveWithSigningKeyAndStorageWiring(t *testing.T) {
	// Arrange
	sets := archiveSets()
	sets["archiveJob.s3Endpoint"] = "https://s3.example.com"
	sets["archiveJob.margin"] = "15m"

	// Act
	cj := renderCronJob(t, sets, "audit-admin-archive")
	spec := cj.Spec.JobTemplate.Spec.Template.Spec
	c := cronContainer(cj)
	env := envMap(c)

	// Assert
	if strings.Join(c.Args, " ") != "archive" {
		t.Errorf("args = %v, want [archive]", c.Args)
	}
	if cj.Spec.ConcurrencyPolicy != "Forbid" {
		t.Errorf("concurrencyPolicy = %q, want Forbid so runs never overlap", cj.Spec.ConcurrencyPolicy)
	}
	if spec.RestartPolicy != "Never" {
		t.Errorf("restartPolicy = %q, want Never", spec.RestartPolicy)
	}
	if got := secretRef(c, "AUDIT_ADMIN_DATABASE_URL"); got != "audit-database/url" {
		t.Errorf("database URL = %q", got)
	}
	if got := secretRef(c, "AUDIT_CLICKHOUSE_DSN"); got != "audit-clickhouse/runtime-dsn" {
		t.Errorf("runtime DSN = %q", got)
	}
	if got := secretRef(c, "AUDIT_ADMIN_HYDRA_CLIENT_SECRET"); got != "audit-hydra/client-secret" {
		t.Errorf("hydra secret = %q", got)
	}
	for name, want := range map[string]string{
		"AUDIT_ADMIN_STORAGE_ADDR":             "storage-admin.storage.svc.cluster.local:8102",
		"AUDIT_ADMIN_IAM_PLATFORM_ADMIN_ADDR":  "iam-admin.iam.svc.cluster.local:8083",
		"AUDIT_ADMIN_HYDRA_CLIENT_ID":          "audit-log-service",
		"AUDIT_ADMIN_HYDRA_TOKEN_URL":          "https://platform.example.com/oauth2/token",
		"AUDIT_ADMIN_ARCHIVE_S3_ENDPOINT":      "https://s3.example.com",
		"AUDIT_ADMIN_ARCHIVE_MARGIN":           "15m",
		"AUDIT_ADMIN_ARCHIVE_SIGNING_KEY_FILE": "/etc/minerva/archive-signing/signing-key.pem",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	var secretName string
	for _, v := range spec.Volumes {
		if v.Name == "archive-signing-key" && v.Secret != nil {
			secretName = v.Secret.SecretName
		}
	}
	if secretName != "audit-archive-signing" {
		t.Errorf("signing key volume secret = %q", secretName)
	}
	mounted := false
	for _, m := range c.VolumeMounts {
		mounted = mounted || (m.Name == "archive-signing-key" && m.MountPath == "/etc/minerva/archive-signing" && m.ReadOnly)
	}
	if !mounted {
		t.Error("the signing key must be mounted read-only")
	}
	if _, ok := env["AUDIT_CLICKHOUSE_PRUNE_DSN"]; ok {
		t.Error("the archive Job must not hold the prune credential")
	}
}

func TestArchiveCronJobOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	// Arrange / Act
	env := envMap(cronContainer(renderCronJob(t, archiveSets(), "audit-admin-archive")))

	// Assert
	for _, name := range []string{"AUDIT_ADMIN_ARCHIVE_S3_ENDPOINT", "AUDIT_ADMIN_ARCHIVE_MARGIN"} {
		if _, ok := env[name]; ok {
			t.Errorf("%s is set by default; the process default must apply", name)
		}
	}
}

func TestArchiveCronJobFailsWithoutEachRequiredValue(t *testing.T) {
	required := []string{
		"archiveJob.signingKeySecretRef.name", "archiveJob.signingKeySecretRef.key",
		"archive.storageAddr", "archive.iamPlatformAdminAddr",
		"hydra.tokenURL", "hydra.clientID", "hydra.clientSecretRef.name", "hydra.clientSecretRef.key",
	}
	for _, key := range required {
		t.Run(key, func(t *testing.T) {
			// Arrange
			sets := archiveSets()
			delete(sets, key)

			// Act
			out, err := helmTemplate(sets)

			// Assert
			if err == nil {
				t.Fatalf("rendered the archive Job without %s:\n%s", key, out)
			}
		})
	}
}

func TestPruneCronJobRunsPruneWithOnlyThePruneCredential(t *testing.T) {
	// Arrange / Act
	cj := renderCronJob(t, withSets(pruneJobSets), "audit-admin-prune")
	c := cronContainer(cj)
	env := envMap(c)

	// Assert
	if strings.Join(c.Args, " ") != "prune" {
		t.Errorf("args = %v, want [prune]", c.Args)
	}
	if cj.Spec.ConcurrencyPolicy != "Forbid" {
		t.Errorf("concurrencyPolicy = %q, want Forbid", cj.Spec.ConcurrencyPolicy)
	}
	if got := secretRef(c, "AUDIT_CLICKHOUSE_PRUNE_DSN"); got != "audit-clickhouse/prune-dsn" {
		t.Errorf("prune DSN = %q", got)
	}
	if got := secretRef(c, "AUDIT_ADMIN_DATABASE_URL"); got != "audit-database/url" {
		t.Errorf("database URL = %q", got)
	}
	if got := secretRef(c, "AUDIT_CLICKHOUSE_DSN"); got != "audit-clickhouse/runtime-dsn" {
		t.Errorf("runtime DSN = %q", got)
	}
	for _, name := range []string{"AUDIT_ADMIN_ARCHIVE_SIGNING_KEY_FILE", "AUDIT_ADMIN_HYDRA_CLIENT_SECRET", "AUDIT_ADMIN_STORAGE_ADDR", "AUDIT_CLICKHOUSE_MIGRATE_DSN"} {
		if _, ok := env[name]; ok {
			t.Errorf("the prune Job must not hold %s", name)
		}
	}
}

func TestPruneCronJobFailsWithoutThePruneDSN(t *testing.T) {
	for _, key := range []string{"pruneJob.clickhousePruneDsnSecretRef.name", "pruneJob.clickhousePruneDsnSecretRef.key"} {
		t.Run(key, func(t *testing.T) {
			// Arrange
			sets := withSets(pruneJobSets)
			delete(sets, key)

			// Act
			out, err := helmTemplate(sets)

			// Assert
			if err == nil {
				t.Fatalf("rendered the prune Job without %s:\n%s", key, out)
			}
		})
	}
}

func TestCronJobsRunNonRootReadOnlyAndKeepBoundedHistory(t *testing.T) {
	// Arrange
	sets := archiveSets()
	for k, v := range pruneJobSets {
		sets[k] = v
	}

	// Act / Assert
	for _, name := range []string{"audit-admin-archive", "audit-admin-prune"} {
		cj := renderCronJob(t, sets, name)
		spec := cj.Spec.JobTemplate.Spec.Template.Spec
		c := cronContainer(cj)
		if spec.SecurityContext.RunAsNonRoot == nil || !*spec.SecurityContext.RunAsNonRoot {
			t.Errorf("%s must set runAsNonRoot", name)
		}
		if c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem ||
			c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
			t.Errorf("%s container must be read-only without privilege escalation", name)
		}
		if c.Image != "registry.example/minerva/audit-admin:v0.0.1" {
			t.Errorf("%s image = %q", name, c.Image)
		}
		if cj.Spec.Schedule == "" {
			t.Errorf("%s has no schedule", name)
		}
		if cj.Spec.SuccessfulJobsHistoryLimit == nil {
			t.Errorf("%s must bound its job history", name)
		}
		if cj.Spec.JobTemplate.Spec.BackoffLimit == nil || *cj.Spec.JobTemplate.Spec.BackoffLimit > 3 {
			t.Errorf("%s backoffLimit = %v, want a small bound", name, cj.Spec.JobTemplate.Spec.BackoffLimit)
		}
	}
}

// The process runs as a non-root user, and a Secret volume is owned by root: without an fsGroup and
// group read permission it gets "permission denied" on the signing key and never archives anything.
func TestArchiveSigningKeyIsReadableByTheNonRootProcess(t *testing.T) {
	// Arrange
	out, err := helmTemplate(archiveSets())
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	type jobPod struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
		Spec struct {
			JobTemplate struct {
				Spec struct {
					Template struct {
						Spec struct {
							SecurityContext struct {
								FSGroup int `yaml:"fsGroup"`
							} `yaml:"securityContext"`
							Volumes []struct {
								Name   string `yaml:"name"`
								Secret struct {
									DefaultMode int `yaml:"defaultMode"`
								} `yaml:"secret"`
							} `yaml:"volumes"`
						} `yaml:"spec"`
					} `yaml:"template"`
				} `yaml:"spec"`
			} `yaml:"jobTemplate"`
		} `yaml:"spec"`
	}

	// Act
	var pod jobPod
	for _, doc := range strings.Split(out, "\n---") {
		var j jobPod
		if err := yaml.Unmarshal([]byte(doc), &j); err != nil {
			t.Fatalf("unmarshal %q: %v", doc, err)
		}
		if j.Kind == "CronJob" && j.Metadata.Name == "audit-admin-archive" {
			pod = j
		}
	}

	// Assert
	spec := pod.Spec.JobTemplate.Spec.Template.Spec
	if spec.SecurityContext.FSGroup == 0 {
		t.Error("archive pod has no fsGroup, so the Secret volume stays readable by root only")
	}
	if len(spec.Volumes) != 1 || spec.Volumes[0].Secret.DefaultMode != 0o440 {
		t.Errorf("signing key volume must be group readable (0440), got %+v", spec.Volumes)
	}
}
