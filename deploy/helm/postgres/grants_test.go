package postgreschart

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type grantJob struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
	Spec struct {
		Template struct {
			Metadata struct {
				Labels map[string]string `yaml:"labels"`
			} `yaml:"metadata"`
			Spec struct {
				Containers []struct {
					Command []string `yaml:"command"`
					Env     []struct {
						Name      string `yaml:"name"`
						Value     string `yaml:"value"`
						ValueFrom struct {
							SecretKeyRef struct {
								Name string `yaml:"name"`
								Key  string `yaml:"key"`
							} `yaml:"secretKeyRef"`
						} `yaml:"valueFrom"`
					} `yaml:"env"`
				} `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

// Every database in the values has PUBLIC's CONNECT revoked by its own role, so
// a service's role cannot open another service's database (ADR-0158).
func TestPublicConnectIsRevokedOnEveryDatabase(t *testing.T) {
	// Arrange / Act
	out, err := helmTemplate(baseSets())
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	var job grantJob
	for _, doc := range strings.Split(out, "\n---") {
		var o grantJob
		if err := yaml.Unmarshal([]byte(doc), &o); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if o.Kind == "Job" {
			job = o
		}
	}

	// Assert
	if got := job.Metadata.Annotations["helm.sh/hook"]; got != "post-install,post-upgrade" {
		t.Fatalf("hook = %q: it must run on every install and upgrade", got)
	}
	container := job.Spec.Template.Spec.Containers[0]
	passwords := map[string]bool{}
	var databases []string
	for _, e := range container.Env {
		if e.Name == "DATABASES" {
			databases = strings.Fields(e.Value)
		}
		if e.ValueFrom.SecretKeyRef.Key == "password" {
			passwords[e.ValueFrom.SecretKeyRef.Name] = true
		}
	}
	var want []string
	for _, db := range ofKind(render(t, baseSets()), "Database") {
		want = append(want, db.Spec.Name)
		if !passwords["postgres-"+db.Spec.Name] {
			t.Errorf("no password of role %s for the revoke", db.Spec.Name)
		}
	}
	if len(want) == 0 || strings.Join(databases, " ") != strings.Join(want, " ") {
		t.Errorf("DATABASES = %v, want every Database %v", databases, want)
	}
	if script := strings.Join(container.Command, " "); !strings.Contains(script, "REVOKE CONNECT, TEMPORARY ON DATABASE") {
		t.Errorf("command does not revoke: %s", script)
	}
}

// The Job must reach Postgres through the NetworkPolicy that closes 5432.
func TestTheRevokeJobMayConnect(t *testing.T) {
	out, err := helmTemplate(baseSets())
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	if !strings.Contains(out, "app.kubernetes.io/name: postgres-db-grants") ||
		strings.Count(out, "app.kubernetes.io/name: postgres-db-grants") < 2 {
		t.Errorf("want the label on the Job's Pod and in the Cluster's NetworkPolicy")
	}
}

// The limit belongs to each service's database: on the whole cluster it also cancels the
// pg_backup_start of a base backup, which waits for a checkpoint of minutes.
func TestStatementTimeoutIsSetOnEachDatabaseOnly(t *testing.T) {
	sets := baseSets()
	sets["statementTimeout"] = "60s"
	out, err := helmTemplate(sets)
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	if !strings.Contains(out, `ALTER DATABASE \"$db\" SET statement_timeout = '60s'`) {
		t.Error("the grants Job does not set the limit on each database")
	}
	if out, err = helmTemplate(baseSets()); err != nil || strings.Contains(out, "statement_timeout") {
		t.Errorf("without the value nothing is set (%v)", err)
	}
	sets["statementTimeout"] = "60s'; DROP"
	if _, err = helmTemplate(sets); err == nil {
		t.Error("a value that is no duration is accepted")
	}
}
