package manifest

import (
	"context"
	"strings"
	"testing"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type fakeLookup struct {
	projects []*projectv1.Project
	envs     map[string][]*projectv1.Environment
	calls    int
}

func (f *fakeLookup) Projects(context.Context) ([]*projectv1.Project, error) {
	f.calls++
	return f.projects, nil
}

func (f *fakeLookup) Environments(_ context.Context, projectID string) ([]*projectv1.Environment, error) {
	f.calls++
	return f.envs[projectID], nil
}

func newFake() *fakeLookup {
	return &fakeLookup{
		projects: []*projectv1.Project{{ProjectId: "p1", Name: "shop"}, {ProjectId: "p2", Name: "blog"}, {ProjectId: "p3", Name: "shop"}},
		envs: map[string][]*projectv1.Environment{
			"p2": {{EnvironmentId: "e1", ProjectId: "p2", Name: "prod"}},
		},
	}
}

func parseOne(t *testing.T, src string) []Resource {
	t.Helper()
	rs, err := Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

func TestResolve_ResolvesProjectAndEnvironmentByName(t *testing.T) {
	rs := parseOne(t, "apiVersion: minerva.dev/v1\nkind: Application\nmetadata: {name: web, project: blog, environment: prod}\n")

	got, err := Resolve(context.Background(), newFake(), rs, Scope{})

	if err != nil {
		t.Fatal(err)
	}
	if got[0].ProjectID != "p2" || got[0].EnvironmentID != "e1" {
		t.Fatalf("got project=%q env=%q", got[0].ProjectID, got[0].EnvironmentID)
	}
}

func TestResolve_AcceptsProjectID(t *testing.T) {
	rs := parseOne(t, "apiVersion: minerva.dev/v1\nkind: Topic\nmetadata: {name: orders, project: p2}\n")

	got, err := Resolve(context.Background(), newFake(), rs, Scope{})

	if err != nil || got[0].ProjectID != "p2" {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestResolve_FlagsOverrideFile(t *testing.T) {
	rs := parseOne(t, "apiVersion: minerva.dev/v1\nkind: Application\nmetadata: {name: web, project: shop, environment: staging}\n")

	got, err := Resolve(context.Background(), newFake(), rs, Scope{Project: "blog", Environment: "prod"})

	if err != nil || got[0].ProjectID != "p2" || got[0].EnvironmentID != "e1" {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestResolve_UnknownProjectFails(t *testing.T) {
	rs := parseOne(t, "apiVersion: minerva.dev/v1\nkind: Topic\nmetadata: {name: orders, project: nope}\n")

	_, err := Resolve(context.Background(), newFake(), rs, Scope{})

	if err == nil || !strings.Contains(err.Error(), `project "nope" not found`) {
		t.Fatalf("err = %v", err)
	}
}

func TestResolve_AmbiguousProjectNameAsksForID(t *testing.T) {
	rs := parseOne(t, "apiVersion: minerva.dev/v1\nkind: Topic\nmetadata: {name: orders, project: shop}\n")

	_, err := Resolve(context.Background(), newFake(), rs, Scope{})

	if err == nil || !strings.Contains(err.Error(), "ambiguous") || !strings.Contains(err.Error(), "p1") {
		t.Fatalf("err = %v", err)
	}
}

func TestResolve_MissingProjectOrEnvironmentIsReported(t *testing.T) {
	rs := parseOne(t, "apiVersion: minerva.dev/v1\nkind: Application\nmetadata: {name: web}\n")

	_, err := Resolve(context.Background(), newFake(), rs, Scope{})

	if err == nil || !strings.Contains(err.Error(), "project is required") {
		t.Fatalf("err = %v", err)
	}
	_, err = Resolve(context.Background(), newFake(), rs, Scope{Project: "blog"})
	if err == nil || !strings.Contains(err.Error(), "environment is required") {
		t.Fatalf("err = %v", err)
	}
}

func TestResolve_EnvironmentDeclaredInManifestMayBeMissing(t *testing.T) {
	rs := parseOne(t, `apiVersion: minerva.dev/v1
kind: Environment
metadata: {name: staging, project: blog}
---
apiVersion: minerva.dev/v1
kind: Application
metadata: {name: web, project: blog, environment: staging}
`)

	got, err := Resolve(context.Background(), newFake(), rs, Scope{})

	if err != nil {
		t.Fatal(err)
	}
	if got[1].EnvironmentID != "" || !got[1].EnvironmentPending {
		t.Fatalf("got %+v", got[1])
	}
}

func TestResolve_UndeclaredMissingEnvironmentFails(t *testing.T) {
	rs := parseOne(t, "apiVersion: minerva.dev/v1\nkind: Application\nmetadata: {name: web, project: blog, environment: staging}\n")

	_, err := Resolve(context.Background(), newFake(), rs, Scope{})

	if err == nil || !strings.Contains(err.Error(), `environment "staging" not found`) {
		t.Fatalf("err = %v", err)
	}
}

func TestResolve_ProjectScopedKindIgnoresEnvironmentFlag(t *testing.T) {
	rs := parseOne(t, "apiVersion: minerva.dev/v1\nkind: Topic\nmetadata: {name: orders, project: blog}\n")

	got, err := Resolve(context.Background(), newFake(), rs, Scope{Environment: "prod"})

	if err != nil || got[0].EnvironmentID != "" {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestResolve_CachesLookups(t *testing.T) {
	rs := parseOne(t, `apiVersion: minerva.dev/v1
kind: Application
metadata: {name: a, project: blog, environment: prod}
---
apiVersion: minerva.dev/v1
kind: Application
metadata: {name: b, project: blog, environment: prod}
`)
	f := newFake()

	if _, err := Resolve(context.Background(), f, rs, Scope{}); err != nil {
		t.Fatal(err)
	}

	if f.calls != 2 {
		t.Fatalf("lookups = %d, want 2 (one projects list, one environments list)", f.calls)
	}
}
