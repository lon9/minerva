package manifest

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"strings"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/sdk/go/project"
)

// Lookup is the read side the resolver needs. ProjectLookup adapts the
// SDK client; tests use a fake.
type Lookup interface {
	Projects(ctx context.Context) ([]*projectv1.Project, error)
	Environments(ctx context.Context, projectID string) ([]*projectv1.Environment, error)
}

// Scope carries caller overrides (CLI --project / --environment). A
// non-empty value wins over the manifest file's metadata.
type Scope struct {
	Project     string
	Environment string
}

// Resolved is a Resource with its scope turned into ids.
type Resolved struct {
	Resource
	ProjectID     string
	EnvironmentID string
	// EnvironmentPending is set when the Environment does not exist yet
	// but the same manifest declares it; EnvironmentID is then empty until
	// apply creates it.
	EnvironmentPending bool
}

// Resolve turns metadata.project / metadata.environment (after applying
// overrides) into ids. Project is matched by id or by name; names are unique
// within an Organization, so a name shared across Organizations is reported
// as ambiguous and the id must be given. Every problem is reported at once.
func Resolve(ctx context.Context, lk Lookup, rs []Resource, over Scope) ([]Resolved, error) {
	r := &resolver{lk: lk, envs: map[string][]*projectv1.Environment{}}
	declared := declaredEnvironments(rs, over)

	var (
		out  = make([]Resolved, 0, len(rs))
		errs []error
	)
	for _, res := range rs {
		got, err := r.one(ctx, res, over, declared)
		if err != nil {
			errs = append(errs, fmt.Errorf("document %d: %s %q: %w", res.Document, res.Kind, res.Metadata.Name, err))
			continue
		}
		out = append(out, got)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return out, nil
}

type resolver struct {
	lk       Lookup
	projects []*projectv1.Project
	loaded   bool
	envs     map[string][]*projectv1.Environment
}

func (r *resolver) one(ctx context.Context, res Resource, over Scope, declared map[[2]string]bool) (Resolved, error) {
	projectRef := pick(over.Project, res.Metadata.Project)
	if projectRef == "" {
		return Resolved{}, errors.New("project is required (set metadata.project or pass --project)")
	}
	projectID, err := r.project(ctx, projectRef)
	if err != nil {
		return Resolved{}, err
	}
	got := Resolved{Resource: res, ProjectID: projectID}
	if kinds[res.Kind].projectScoped {
		return got, nil
	}

	envName := pick(over.Environment, res.Metadata.Environment)
	if envName == "" {
		return Resolved{}, errors.New("environment is required (set metadata.environment or pass --environment)")
	}
	envID, err := r.environment(ctx, projectID, envName)
	if err != nil {
		return Resolved{}, err
	}
	switch {
	case envID != "":
		got.EnvironmentID = envID
	case declared[[2]string{projectRef, envName}]:
		got.EnvironmentPending = true
	default:
		return Resolved{}, fmt.Errorf("environment %q not found in project %q (declare it as an Environment in the manifest or create it first)", envName, projectRef)
	}
	return got, nil
}

func (r *resolver) project(ctx context.Context, ref string) (string, error) {
	if !r.loaded {
		ps, err := r.lk.Projects(ctx)
		if err != nil {
			return "", fmt.Errorf("list projects: %w", err)
		}
		r.projects, r.loaded = ps, true
	}
	var byName []string
	for _, p := range r.projects {
		if p.GetProjectId() == ref {
			return p.GetProjectId(), nil
		}
		if p.GetName() == ref {
			byName = append(byName, p.GetProjectId())
		}
	}
	switch len(byName) {
	case 0:
		return "", fmt.Errorf("project %q not found", ref)
	case 1:
		return byName[0], nil
	default:
		return "", fmt.Errorf("project name %q is ambiguous (ids: %s); use the project id", ref, strings.Join(byName, ", "))
	}
}

// environment returns "" when the Environment does not exist.
func (r *resolver) environment(ctx context.Context, projectID, name string) (string, error) {
	envs, ok := r.envs[projectID]
	if !ok {
		var err error
		if envs, err = r.lk.Environments(ctx, projectID); err != nil {
			return "", fmt.Errorf("list environments: %w", err)
		}
		r.envs[projectID] = envs
	}
	for _, e := range envs {
		if e.GetName() == name {
			return e.GetEnvironmentId(), nil
		}
	}
	return "", nil
}

// declaredEnvironments is keyed by (project reference as written, name). A
// manifest that declares an Environment under one reference and uses it under
// another spelling of the same project (name vs id) is treated as not
// declared, which fails loudly rather than guessing.
func declaredEnvironments(rs []Resource, over Scope) map[[2]string]bool {
	m := map[[2]string]bool{}
	for _, res := range rs {
		if res.Kind == KindEnvironment {
			m[[2]string{pick(over.Project, res.Metadata.Project), res.Metadata.Name}] = true
		}
	}
	return m
}

func pick(override, fromFile string) string {
	if override != "" {
		return override
	}
	return fromFile
}

// ProjectLookup adapts the SDK project client to Lookup.
type ProjectLookup struct{ Client *project.Client }

func (l ProjectLookup) Projects(ctx context.Context) ([]*projectv1.Project, error) {
	return collect(l.Client.ListProjects(ctx))
}

func (l ProjectLookup) Environments(ctx context.Context, projectID string) ([]*projectv1.Environment, error) {
	return collect(l.Client.ListEnvironments(ctx, projectID))
}

func collect[T any](seq iter.Seq2[T, error]) ([]T, error) {
	var out []T
	for v, err := range seq {
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}
