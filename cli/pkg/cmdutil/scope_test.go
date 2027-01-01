package cmdutil

import (
	"errors"
	"iter"
	"strings"
	"testing"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

const (
	projectUUID = "11111111-1111-1111-1111-111111111111"
	envUUID     = "22222222-2222-2222-2222-222222222222"
)

func projectsOf(ps ...*projectv1.Project) func() iter.Seq2[*projectv1.Project, error] {
	return func() iter.Seq2[*projectv1.Project, error] {
		return func(yield func(*projectv1.Project, error) bool) {
			for _, p := range ps {
				if !yield(p, nil) {
					return
				}
			}
		}
	}
}

func failingProjects() iter.Seq2[*projectv1.Project, error] {
	return func(yield func(*projectv1.Project, error) bool) { yield(nil, errors.New("unavailable")) }
}

func envsOf(es ...*projectv1.Environment) func(string) iter.Seq2[*projectv1.Environment, error] {
	return func(string) iter.Seq2[*projectv1.Environment, error] {
		return func(yield func(*projectv1.Environment, error) bool) {
			for _, e := range es {
				if !yield(e, nil) {
					return
				}
			}
		}
	}
}

func TestResolveScope_NamesBecomeIDs(t *testing.T) {
	// Arrange
	project, env := "shop", "staging"
	look := scopeLookup{
		projects:     projectsOf(&projectv1.Project{ProjectId: projectUUID, Name: "shop"}),
		environments: envsOf(&projectv1.Environment{EnvironmentId: envUUID, Name: "staging"}),
	}

	// Act
	err := resolveScope(&project, &env, true, look)

	// Assert
	if err != nil || project != projectUUID || env != envUUID {
		t.Errorf("project=%q env=%q err=%v", project, env, err)
	}
}

func TestResolveScope_UUIDsPassThroughWithoutLookups(t *testing.T) {
	// Arrange
	project, env := projectUUID, envUUID

	// Act
	err := resolveScope(&project, &env, true, scopeLookup{})

	// Assert
	if err != nil || project != projectUUID || env != envUUID {
		t.Errorf("project=%q env=%q err=%v", project, env, err)
	}
}

func TestResolveScope_MissingValueMentionsDefaults(t *testing.T) {
	// Arrange
	project, env := "", ""

	// Act
	err := resolveScope(&project, &env, true, scopeLookup{})

	// Assert
	if err == nil || !strings.Contains(err.Error(), "--project") || !strings.Contains(err.Error(), "set-scope") {
		t.Errorf("err = %v, want --project hint with set-scope", err)
	}
}

func TestResolveScope_UnknownNameIsAClearError(t *testing.T) {
	// Arrange
	project, env := "ghost", ""
	look := scopeLookup{projects: projectsOf(&projectv1.Project{ProjectId: projectUUID, Name: "shop"})}

	// Act
	err := resolveScope(&project, &env, false, look)

	// Assert
	if err == nil || !strings.Contains(err.Error(), `no Project named "ghost"`) {
		t.Errorf("err = %v", err)
	}
}

func TestResolveScope_LookupFailureLeavesTheValueForTheServerToJudge(t *testing.T) {
	// Arrange
	project, env := "p-1", ""
	look := scopeLookup{projects: func() iter.Seq2[*projectv1.Project, error] { return failingProjects() }}

	// Act
	err := resolveScope(&project, &env, false, look)

	// Assert
	if err != nil || project != "p-1" {
		t.Errorf("project=%q err=%v, want value kept", project, err)
	}
}

func TestResolveScope_EnvironmentOptionalWhenNotNeeded(t *testing.T) {
	// Arrange
	project, env := projectUUID, ""

	// Act
	err := resolveScope(&project, &env, false, scopeLookup{})

	// Assert
	if err != nil || env != "" {
		t.Errorf("env=%q err=%v", env, err)
	}
}

func TestMatchByName_UUIDIsNotLookedUp(t *testing.T) {
	// Arrange
	called := false
	seq := func(yield func(*projectv1.Project, error) bool) { called = true }

	// Act
	id, found, err := MatchByName("Project", projectUUID, iter.Seq2[*projectv1.Project, error](seq), (*projectv1.Project).GetProjectId, (*projectv1.Project).GetName)

	// Assert
	if err != nil || found || id != "" || called {
		t.Errorf("id=%q found=%v err=%v called=%v", id, found, err, called)
	}
}

// Ids of workloads are not UUIDs (app-..., job-...), so they are only known from the listing.
func TestMatchByName_AnIDThatIsNotAUUIDIsAccepted(t *testing.T) {
	// Arrange
	seq := func(yield func(*projectv1.Project, error) bool) {
		yield(&projectv1.Project{ProjectId: "app-abc123", Name: "web"}, nil)
	}

	// Act
	id, found, err := MatchByName("Application", "app-abc123", iter.Seq2[*projectv1.Project, error](seq), (*projectv1.Project).GetProjectId, (*projectv1.Project).GetName)

	// Assert
	if err != nil || !found || id != "app-abc123" {
		t.Errorf("MatchByName = %q, %v, %v; want the id itself", id, found, err)
	}
}
