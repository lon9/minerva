package organizationadminchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The migration Job (ADR-0143): the serving process never migrates, a
// pre-install/pre-upgrade Job does, with a DDL-capable URL of its own if given.

type migrationDoc struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
	Spec struct {
		Template struct {
			Spec struct {
				SecurityContext struct {
					RunAsNonRoot *bool `yaml:"runAsNonRoot"`
				} `yaml:"securityContext"`
				Containers []migrationContainer `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

type migrationContainer struct {
	Image string   `yaml:"image"`
	Args  []string `yaml:"args"`
	Env   []struct {
		Name      string `yaml:"name"`
		ValueFrom *struct {
			SecretKeyRef *struct {
				Name string `yaml:"name"`
				Key  string `yaml:"key"`
			} `yaml:"secretKeyRef"`
		} `yaml:"valueFrom"`
	} `yaml:"env"`
	SecurityContext struct {
		ReadOnlyRootFilesystem *bool `yaml:"readOnlyRootFilesystem"`
	} `yaml:"securityContext"`
}

const migrationDatabaseURLEnv = "ORGANIZATION_ADMIN_DATABASE_URL"

func renderMigrationDocs(t *testing.T, extra map[string]string) []migrationDoc {
	t.Helper()
	args := []string{"template", "organization-admin", ".", "--namespace", "paas-system"}
	for k, v := range requiredSets {
		args = append(args, "--set", k+"="+v)
	}
	for k, v := range extra {
		args = append(args, "--set", k+"="+v)
	}
	cmd := exec.Command("helm", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\n%s", err, stderr.String())
	}
	var docs []migrationDoc
	for _, raw := range strings.Split(stdout.String(), "\n---") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var d migrationDoc
		if err := yaml.Unmarshal([]byte(raw), &d); err != nil {
			t.Fatalf("parse: %v", err)
		}
		docs = append(docs, d)
	}
	return docs
}

func migrationDocOf(t *testing.T, docs []migrationDoc, kind string) migrationContainer {
	t.Helper()
	for _, d := range docs {
		if d.Kind == kind {
			return d.Spec.Template.Spec.Containers[0]
		}
	}
	t.Fatalf("no %s rendered", kind)
	return migrationContainer{}
}

func migrationSecretRef(c migrationContainer, name string) string {
	for _, e := range c.Env {
		if e.Name == name && e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
			return e.ValueFrom.SecretKeyRef.Name + "/" + e.ValueFrom.SecretKeyRef.Key
		}
	}
	return ""
}

func TestMigrationJobRunsBeforeTheReplicasWithOnlyTheDatabaseURL(t *testing.T) {
	// Arrange / Act
	docs := renderMigrationDocs(t, nil)
	var job migrationDoc
	for _, d := range docs {
		if d.Kind == "Job" {
			job = d
		}
	}
	if job.Kind == "" {
		t.Fatal("no Job rendered")
	}
	c := job.Spec.Template.Spec.Containers[0]
	want := requiredSets["database.urlSecretRef.name"] + "/" + requiredSets["database.urlSecretRef.key"]

	// Assert
	if got := job.Metadata.Annotations["helm.sh/hook"]; got != "pre-install,pre-upgrade" {
		t.Errorf("helm.sh/hook = %q, want pre-install,pre-upgrade", got)
	}
	if len(c.Args) != 1 || c.Args[0] != "migrate" {
		t.Errorf("args = %v, want [migrate]", c.Args)
	}
	if c.Image != migrationDocOf(t, docs, "Deployment").Image {
		t.Errorf("image = %q, want the serving image", c.Image)
	}
	if got := migrationSecretRef(c, migrationDatabaseURLEnv); got != want {
		t.Errorf("database URL = %q, want a secretKeyRef to %s", got, want)
	}
	if len(c.Env) != 1 {
		t.Errorf("env = %+v; the Job must receive nothing but the database URL", c.Env)
	}
	if rn := job.Spec.Template.Spec.SecurityContext.RunAsNonRoot; rn == nil || !*rn {
		t.Error("pod must set runAsNonRoot")
	}
	if ro := c.SecurityContext.ReadOnlyRootFilesystem; ro == nil || !*ro {
		t.Error("container must use a read-only root filesystem")
	}
}

func TestMigrationJobUsesItsOwnDatabaseURLWhenGivenSoTheDDLCredentialStaysOffTheServingPods(t *testing.T) {
	// Arrange
	extra := map[string]string{
		"migrationJob.databaseUrlSecretRef.name": "organization-migrate-database",
		"migrationJob.databaseUrlSecretRef.key":  "url",
	}

	// Act
	docs := renderMigrationDocs(t, extra)
	job := migrationDocOf(t, docs, "Job")
	serving := migrationDocOf(t, docs, "Deployment")

	// Assert
	if got := migrationSecretRef(job, migrationDatabaseURLEnv); got != "organization-migrate-database/url" {
		t.Errorf("Job database URL = %q, want the migrate Secret", got)
	}
	if got := migrationSecretRef(serving, migrationDatabaseURLEnv); got == "organization-migrate-database/url" {
		t.Errorf("serving database URL = %q, must stay on the runtime Secret", got)
	}
}

func TestServingDeploymentHasNoMigrateDatabaseURL(t *testing.T) {
	// Arrange / Act
	serving := migrationDocOf(t, renderMigrationDocs(t, nil), "Deployment")

	// Assert
	for _, e := range serving.Env {
		if strings.Contains(e.Name, "MIGRATE") {
			t.Errorf("serving env has %s; the process never migrates", e.Name)
		}
	}
}
