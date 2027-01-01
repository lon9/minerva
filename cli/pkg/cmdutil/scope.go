package cmdutil

import (
	"context"
	"fmt"
	"iter"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

const setScopeHint = "pass it, or set a default with `minerva config profiles set-scope`"

// scopeLookup lists the Projects and Environments a name is matched against.
type scopeLookup struct {
	projects     func() iter.Seq2[*projectv1.Project, error]
	environments func(projectID string) iter.Seq2[*projectv1.Environment, error]
}

// resolveScope turns the --project / --environment values into ids. Empty
// values are an error (environment only when needEnvironment). A UUID is used
// as is; anything else is matched by name. When the listing itself fails, the
// value is left unchanged so the server decides, as it did before names were
// accepted.
func resolveScope(project, environment *string, needEnvironment bool, look scopeLookup) error {
	if *project == "" {
		return fmt.Errorf("--project is required; %s", setScopeHint)
	}
	if needEnvironment && *environment == "" {
		return fmt.Errorf("--environment is required; %s", setScopeHint)
	}
	if _, err := uuid.Parse(*project); err != nil && look.projects != nil {
		id, found, err := MatchByName("Project", *project, look.projects(), (*projectv1.Project).GetProjectId, (*projectv1.Project).GetName)
		if err != nil {
			return err
		}
		if found {
			*project = id
		}
	}
	if *environment == "" {
		return nil
	}
	if _, err := uuid.Parse(*environment); err != nil && look.environments != nil {
		id, found, err := MatchByName("Environment", *environment, look.environments(*project), (*projectv1.Environment).GetEnvironmentId, (*projectv1.Environment).GetName)
		if err != nil {
			return err
		}
		if found {
			*environment = id
		}
	}
	return nil
}

// MatchByName returns the id of the item whose id is ref, or of the single item
// named ref. found is false when the listing could not be read (the caller keeps
// ref as is). A listing that succeeds without a match, or with several, is an error.
func MatchByName[T any](kind, ref string, seq iter.Seq2[T, error], idOf, nameOf func(T) string) (id string, found bool, err error) {
	if _, parseErr := uuid.Parse(ref); parseErr == nil {
		return "", false, nil
	}
	items, listErr := Collect(seq, 0)
	if listErr != nil {
		return "", false, nil
	}
	for _, it := range items {
		// An id that is not a UUID (app-..., job-...) is recognised by the listing.
		if idOf(it) == ref {
			return ref, true, nil
		}
		if nameOf(it) != ref {
			continue
		}
		if id != "" {
			return "", false, fmt.Errorf("more than one %s is named %q; give its id instead", kind, ref)
		}
		id = idOf(it)
	}
	if id == "" {
		return "", false, fmt.Errorf("no %s named %q", kind, ref)
	}
	return id, true, nil
}

// addScopeResolution runs resolveScope before cmd's RunE, filling empty values
// from the active profile's default scope first.
func addScopeResolution(cmd *cobra.Command, f *Factory, project, environment *string, needEnvironment bool) {
	prev := cmd.PreRunE
	cmd.PreRunE = func(c *cobra.Command, args []string) error {
		if prev != nil {
			if err := prev(c, args); err != nil {
				return err
			}
		}
		defProject, defEnvironment := f.DefaultScope()
		if *project == "" {
			*project = defProject
		}
		if *environment == "" && needEnvironment {
			*environment = defEnvironment
		}
		return resolveScope(project, environment, needEnvironment, scopeLookup{
			projects: func() iter.Seq2[*projectv1.Project, error] {
				return lazyClientSeq(c, f, func(cl clientProject) iter.Seq2[*projectv1.Project, error] { return cl.ListProjects(c.Context()) })
			},
			environments: func(projectID string) iter.Seq2[*projectv1.Environment, error] {
				return lazyClientSeq(c, f, func(cl clientProject) iter.Seq2[*projectv1.Environment, error] {
					return cl.ListEnvironments(c.Context(), projectID)
				})
			},
		})
	}
}

// clientProject is the slice of the Project SDK client scope resolution needs.
type clientProject interface {
	ListProjects(ctx context.Context) iter.Seq2[*projectv1.Project, error]
	ListEnvironments(ctx context.Context, projectID string) iter.Seq2[*projectv1.Environment, error]
}

func lazyClientSeq[T any](c *cobra.Command, f *Factory, list func(clientProject) iter.Seq2[T, error]) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		client, err := f.Client(c.Context())
		if err != nil {
			var zero T
			yield(zero, err)
			return
		}
		for v, err := range list(client.Project) {
			if !yield(v, err) {
				return
			}
		}
	}
}

// ResolveProjectRef turns a Project given as a positional argument (an id or
// a name) into its id. A UUID is used as is without a lookup. A name that
// matches no Project is an error; when the listing itself fails the value is
// left for the server to judge, as with --project.
func ResolveProjectRef(c *cobra.Command, f *Factory, ref string) (string, error) {
	seq := lazyClientSeq(c, f, func(cl clientProject) iter.Seq2[*projectv1.Project, error] { return cl.ListProjects(c.Context()) })
	id, found, err := MatchByName("Project", ref, seq, (*projectv1.Project).GetProjectId, (*projectv1.Project).GetName)
	if err != nil {
		return "", err
	}
	if found {
		return id, nil
	}
	return ref, nil
}
