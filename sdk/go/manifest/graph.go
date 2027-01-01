package manifest

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
)

// Order returns the resources sorted so every resource comes after the ones
// it depends on (ADR-0130 decision 14). Dependencies are the refs plus an
// implicit one from each environment-scoped resource to the Environment it
// lives in. A dependency not declared in the manifest is taken to exist
// already and adds no edge. Resources with no ordering between them keep
// their document order.
func Order(rs []Resource) ([]Resource, error) {
	index := make(map[string]int, len(rs))
	for i, r := range rs {
		index[nodeKey(r.Kind, r.Metadata.Project, r.Metadata.Environment, r.Metadata.Name)] = i
	}
	deps := make([][]int, len(rs))
	for i, r := range rs {
		for _, d := range append(dependencyKeys(r), grantKeys(r, rs)...) {
			if j, declared := index[d]; declared {
				deps[i] = append(deps[i], j)
			}
		}
	}
	order, err := topoSort(deps)
	if err != nil {
		var cyc *cycleError
		if !errors.As(err, &cyc) {
			return nil, err
		}
		names := make([]string, len(cyc.members))
		for k, i := range cyc.members {
			names[k] = fmt.Sprintf("%s %q", rs[i].Kind, rs[i].Metadata.Name)
		}
		return nil, fmt.Errorf("dependency cycle among: %s", strings.Join(names, ", "))
	}
	out := make([]Resource, len(order))
	for k, i := range order {
		out[k] = rs[i]
	}
	return out, nil
}

func dependencyKeys(r Resource) []string {
	ks := kinds[r.Kind]
	var keys []string
	if !ks.projectScoped && r.Metadata.Environment != "" {
		keys = append(keys, nodeKey(KindEnvironment, r.Metadata.Project, "", r.Metadata.Environment))
	}
	for key, target := range ks.refs {
		name, ok := r.Refs[key]
		if !ok {
			continue
		}
		env := r.Metadata.Environment
		if kinds[target].projectScoped {
			env = ""
		}
		keys = append(keys, nodeKey(target, r.Metadata.Project, env, name))
	}
	// kvRefs, databaseRefs and volumes name stores and Volumes of the same Environment in spec.
	for _, t := range specTargets(r.Spec) {
		keys = append(keys, nodeKey(t.kind, r.Metadata.Project, r.Metadata.Environment, t.name))
	}
	// A release names a Config of the same Environment in release.configRef:
	// the Config must be applied first so the Release runs its new revision.
	if r.Release != nil && r.Release.ConfigRef != "" {
		keys = append(keys, nodeKey(KindConfig, r.Metadata.Project, r.Metadata.Environment, r.Release.ConfigRef))
	}
	// secretRefs live in spec, not in refs: a Secret of the same manifest must
	// still exist before the Config that copies it.
	for _, name := range referencedSecrets(r.Spec) {
		keys = append(keys, nodeKey(KindSecret, r.Metadata.Project, "", name))
	}
	return keys
}

// grantKeys are what a WorkloadIdentityBinding waits for beyond what it names:
// the RoleBindings of its ServiceAccount and the Project's declared Roles. The
// workload is bound last, so that a run that stops halfway never leaves it with
// access the plan did not show, such as the keys of a Role not yet narrowed.
func grantKeys(r Resource, rs []Resource) []string {
	if r.Kind != KindWorkloadIdentityBinding {
		return nil
	}
	var keys []string
	for _, o := range rs {
		if o.Metadata.Project != r.Metadata.Project {
			continue
		}
		if o.Kind == KindRole || o.Kind == KindRoleBinding && o.Refs["serviceAccount"] == r.Refs["serviceAccount"] {
			keys = append(keys, nodeKey(o.Kind, o.Metadata.Project, "", o.Metadata.Name))
		}
	}
	return keys
}

// referencedSecrets names the Secrets a Config spec copies, each once.
func referencedSecrets(spec proto.Message) []string {
	cfg, ok := spec.(*configv1.CreateConfigRevisionRequest)
	if !ok {
		return nil
	}
	var names []string
	for _, r := range cfg.GetSecretRefs() {
		if !slices.Contains(names, r.GetSecret()) {
			names = append(names, r.GetSecret())
		}
	}
	return names
}

// nodeKey identifies a resource within the manifest. Application and Function
// share one name space, so a ref to either must not match the other.
func nodeKey(kind Kind, project, environment, name string) string {
	return strings.Join([]string{string(kind), project, environment, name}, "\x00")
}

type cycleError struct{ members []int }

func (e *cycleError) Error() string { return "cycle" }

// topoSort returns node indexes with dependencies first (Kahn's algorithm,
// always taking the lowest ready index so document order is kept). deps[i]
// lists the nodes i depends on. On a cycle it returns a *cycleError naming
// the nodes that could not be placed.
func topoSort(deps [][]int) ([]int, error) {
	n := len(deps)
	pending := make([]int, n)
	dependents := make([][]int, n)
	for i, ds := range deps {
		pending[i] = len(ds)
		for _, d := range ds {
			dependents[d] = append(dependents[d], i)
		}
	}
	placed := make([]bool, n)
	order := make([]int, 0, n)
	for len(order) < n {
		next := -1
		for i := range n {
			if !placed[i] && pending[i] == 0 {
				next = i
				break
			}
		}
		if next < 0 {
			var stuck []int
			for i := range n {
				if !placed[i] {
					stuck = append(stuck, i)
				}
			}
			return nil, &cycleError{members: stuck}
		}
		placed[next] = true
		order = append(order, next)
		for _, d := range dependents[next] {
			pending[d]--
		}
	}
	return order, nil
}
