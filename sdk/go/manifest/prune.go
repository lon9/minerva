package manifest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

// ActionDelete is a resource that apply --prune removes (ADR-0130 decision 16).
const ActionDelete Action = "delete"

// prunable lists the kinds apply --prune may delete, in the order it deletes
// them: the reverse of apply, so a CustomDomain goes before the Application it
// points at and a Subscription before its Topic. The data-bearing kinds come
// last; the CLI makes the user type their names again. Environment and Config
// are not here (Config has no delete; an Environment is pruned by pruneEnvironments,
// after all of these, because it takes its children with it).
var prunable = []Kind{
	KindCustomDomain, KindJob, KindApplication, KindFunction,
	KindSubscription, KindTopic, KindDatabase, KindKV, KindBucket, KindSecret,
}

// Lister enumerates the live resources of one kind in a scope. environmentID is
// empty for a project-scoped kind.
type Lister interface {
	List(ctx context.Context, kind Kind, projectID, environmentID string) ([]proto.Message, error)
	// ListWorkspaces returns the names of the Environment's Workspaces. They are
	// not a manifest kind, but they go with the Environment.
	ListWorkspaces(ctx context.Context, projectID, environmentID string) ([]string, error)
}

// PruneEntry is a live resource apply --prune would delete.
type PruneEntry struct {
	// Resolved carries the kind, name and scope ids that Executor.Delete needs.
	Resolved Resolved
	Live     proto.Message
	// Children names the resources ("Kind/name") that go with an Environment,
	// all of them marked by the same manager. Empty for every other kind.
	Children []string
}

// PruneOptions selects what BuildPrune scans beyond the prunable kinds.
type PruneOptions struct {
	// Environments also deletes Environments the manager marked that the
	// manifest does not touch (--prune-environments).
	Environments bool
}

// EnvironmentNotEmptyError refuses to prune an Environment that holds
// resources the manager does not own: deleting it would take them along.
type EnvironmentNotEmptyError struct {
	Environment string
	Children    []string
}

func (e *EnvironmentNotEmptyError) Error() string {
	return fmt.Sprintf("cannot prune Environment %q: it holds resources this manager does not own (%s); delete them first, or adopt them with --adopt (a Workspace cannot be adopted)", e.Environment, strings.Join(e.Children, ", "))
}

// PrunePlan is what apply --prune would delete, in deletion order.
type PrunePlan struct {
	Entries []PruneEntry
	// Managed counts every live resource of a prunable kind that carries the
	// manager's mark in the scanned scopes, declared or not.
	Managed int
}

// PruneLimitError stops a prune that would delete more than half of what the
// manager owns, which is what an empty or truncated manifest looks like.
type PruneLimitError struct{ Delete, Managed int }

func (e *PruneLimitError) Error() string {
	return fmt.Sprintf("prune would delete %d of %d managed resources (more than half); check the manifest, or pass --force-prune", e.Delete, e.Managed)
}

// CheckLimit returns a *PruneLimitError when more than half of the managed
// resources would go and force is off.
func (p PrunePlan) CheckLimit(force bool) error {
	if !force && 2*len(p.Entries) > p.Managed {
		return &PruneLimitError{Delete: len(p.Entries), Managed: p.Managed}
	}
	return nil
}

type pruneScope struct {
	projectID, environmentID, environment string
}

// BuildPrune lists the resources of the scopes rs touches and returns the ones
// marked with mark.Manager that rs does not declare. Resources without a mark,
// or marked by another manager, are never candidates.
func BuildPrune(ctx context.Context, f Finder, rs []Resolved, mark Marking, opts PruneOptions) (PrunePlan, error) {
	l, ok := f.(Lister)
	if !ok {
		return PrunePlan{}, errors.New("prune is not supported: the client cannot list resources")
	}
	if mark.Manager == "" {
		return PrunePlan{}, errors.New("prune needs a manager to tell its own resources from others (--manager)")
	}
	if len(rs) == 0 {
		return PrunePlan{}, errors.New("prune needs a manifest that declares at least one resource")
	}
	declared := declaredSet(rs)
	var plan PrunePlan
	for _, kind := range prunable {
		for _, sc := range pruneScopes(rs, kind) {
			live, err := l.List(ctx, kind, sc.projectID, sc.environmentID)
			if IsServiceNotEnabled(err) {
				continue // a service the Project never enabled owns nothing to prune
			}
			if err != nil {
				return PrunePlan{}, fmt.Errorf("list %s: %w", kind, err)
			}
			for _, m := range live {
				if managerOf(m) != mark.Manager || !inScope(m, sc) || pendingDeletion(m) {
					continue
				}
				plan.Managed++
				name := liveName(m)
				if declared[declaredKey(kind, sc.projectID, sc.environmentID, name)] {
					continue
				}
				plan.Entries = append(plan.Entries, PruneEntry{
					Resolved: Resolved{
						Resource:  Resource{Kind: kind, Metadata: Metadata{Name: name, Environment: sc.environment}},
						ProjectID: sc.projectID, EnvironmentID: sc.environmentID,
					},
					Live: m,
				})
			}
		}
	}
	if opts.Environments {
		if err := pruneEnvironments(ctx, l, rs, mark, declared, &plan); err != nil {
			return PrunePlan{}, err
		}
	}
	return plan, nil
}

func declaredKey(kind Kind, projectID, environmentID, name string) string {
	return nodeKey(kind, projectID, environmentID, name)
}

func declaredSet(rs []Resolved) map[string]bool {
	set := make(map[string]bool, len(rs))
	for _, r := range rs {
		env := r.EnvironmentID
		if kinds[r.Kind].projectScoped {
			env = ""
		}
		set[declaredKey(r.Kind, r.ProjectID, env, r.Metadata.Name)] = true
	}
	return set
}

// pruneScopes returns the scopes kind is listed in: every Project rs touches
// for a project-scoped kind, every existing Environment of rs otherwise.
func pruneScopes(rs []Resolved, kind Kind) []pruneScope {
	var scopes []pruneScope
	add := func(sc pruneScope) {
		if !slices.Contains(scopes, sc) {
			scopes = append(scopes, sc)
		}
	}
	for _, r := range rs {
		switch {
		case r.ProjectID == "":
		case kinds[kind].projectScoped:
			add(pruneScope{projectID: r.ProjectID})
		case r.EnvironmentID != "" && !kinds[r.Kind].projectScoped:
			add(pruneScope{projectID: r.ProjectID, environmentID: r.EnvironmentID, environment: r.Metadata.Environment})
		}
	}
	return scopes
}

// inScope guards against a lister that returns more than the scope it was
// asked for: a CustomDomain list is project-wide unless filtered, and a domain
// of another environment would look undeclared here.
func inScope(m proto.Message, sc pruneScope) bool {
	if d, ok := m.(*routingv1.CustomDomain); ok {
		return d.GetEnvironmentId() == sc.environmentID
	}
	return true
}

// pendingDeletion reports a resource whose deletion was already requested and
// is only waiting out its grace period (a Bucket, a Secret). It is gone as far as
// prune is concerned: deleting it again would change nothing.
func pendingDeletion(m proto.Message) bool {
	switch v := m.(type) {
	case *storagev1.Bucket:
		return v.GetDeleteRequestTime() != nil
	case *secretv1.Secret:
		return v.GetDeleteTime() != nil
	}
	return false
}

// liveName is the manifest name of a live resource.
func liveName(m proto.Message) string {
	switch v := m.(type) {
	case *routingv1.CustomDomain:
		return v.GetHostname()
	case hasName:
		return v.GetName()
	}
	return ""
}

// Prune deletes the entries of p in order, stopping at the first failure. A
// resource that is already gone counts as deleted.
func (a *applier) prune(ctx context.Context, p PrunePlan) []Outcome {
	var outs []Outcome
	for i, e := range p.Entries {
		out := outcomeOf(e.Resolved, StatusDeleted)
		if err := a.x.Delete(ctx, e.Resolved, e.Live); err != nil && !isNotFound(err) {
			out = a.fail(e.Resolved, err)
			outs = append(outs, out)
			for _, rest := range p.Entries[i+1:] {
				outs = append(outs, outcomeOf(rest.Resolved, StatusSkipped))
			}
			return outs
		}
		outs = append(outs, out)
	}
	return outs
}

// envChildKinds are the kinds that live inside an Environment and go when it
// does. Config has no mark and no delete, and is removed with the namespace.
var envChildKinds = []Kind{KindApplication, KindFunction, KindJob, KindVolume, KindDatabase, KindKV, KindCustomDomain}

// pruneEnvironments appends the Environments the manager marked that rs neither
// declares nor touches. An Environment holding a resource the manager does not
// own is an error, never a candidate: the delete would take that resource too.
func pruneEnvironments(ctx context.Context, l Lister, rs []Resolved, mark Marking, declared map[string]bool, plan *PrunePlan) error {
	var projects []string
	for _, r := range rs {
		if r.ProjectID != "" && !slices.Contains(projects, r.ProjectID) {
			projects = append(projects, r.ProjectID)
		}
	}
	for _, projectID := range projects {
		live, err := l.List(ctx, KindEnvironment, projectID, "")
		if err != nil {
			return fmt.Errorf("list %s: %w", KindEnvironment, err)
		}
		for _, m := range live {
			if managerOf(m) != mark.Manager {
				continue
			}
			plan.Managed++
			name := liveName(m)
			id, _ := idOf(m, liveIDField[KindEnvironment])
			if declared[declaredKey(KindEnvironment, projectID, "", name)] || touchesEnvironment(rs, projectID, id, name) {
				continue
			}
			children, err := ownedChildren(ctx, l, projectID, id, name, mark)
			if err != nil {
				return err
			}
			plan.Entries = append(plan.Entries, PruneEntry{
				Resolved: Resolved{
					Resource:  Resource{Kind: KindEnvironment, Metadata: Metadata{Name: name}},
					ProjectID: projectID,
				},
				Live:     m,
				Children: children,
			})
		}
	}
	return nil
}

// touchesEnvironment reports whether rs declares a resource inside the Environment.
func touchesEnvironment(rs []Resolved, projectID, id, name string) bool {
	for _, r := range rs {
		if r.ProjectID != projectID || kinds[r.Kind].projectScoped {
			continue
		}
		if (id != "" && r.EnvironmentID == id) || r.Metadata.Environment == name {
			return true
		}
	}
	return false
}

// ownedChildren lists what the Environment holds. Every child must carry the
// manager's mark; the rest are reported together in an EnvironmentNotEmptyError.
func ownedChildren(ctx context.Context, l Lister, projectID, environmentID, environment string, mark Marking) ([]string, error) {
	var owned, foreign []string
	for _, kind := range envChildKinds {
		live, err := l.List(ctx, kind, projectID, environmentID)
		if IsServiceNotEnabled(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", kind, err)
		}
		sc := pruneScope{projectID: projectID, environmentID: environmentID}
		for _, m := range live {
			if !inScope(m, sc) {
				continue
			}
			label := fmt.Sprintf("%s/%s", kind, liveName(m))
			if managerOf(m) == mark.Manager {
				owned = append(owned, label)
			} else {
				foreign = append(foreign, label)
			}
		}
	}
	workspaces, err := l.ListWorkspaces(ctx, projectID, environmentID)
	if err != nil && !IsServiceNotEnabled(err) {
		return nil, fmt.Errorf("list Workspaces: %w", err)
	}
	for _, name := range workspaces {
		foreign = append(foreign, "Workspace/"+name) // no mark, so never the manager's
	}
	if len(foreign) > 0 {
		return nil, &EnvironmentNotEmptyError{Environment: environment, Children: foreign}
	}
	return owned, nil
}
