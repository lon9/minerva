// Package svcgraph is the pure service-dependency-graph logic behind ADR-0075:
// cycle validation at catalog registration, the auto-enable order, the
// disable-blocking check, and the staged deletion order used by Project
// Service's cascade (ADR-0074). It has no I/O so IAM and Project Service can
// share it.
package svcgraph

import (
	"errors"
	"fmt"
	"sort"
)

// Kind is the type of a dependency edge (ADR-0075 Decision 5).
type Kind int

const (
	// Hard: the service cannot provide its main function without the target.
	Hard Kind = iota + 1
	// Soft: needed only for a particular configuration; affects deletion
	// order only.
	Soft
	// Cleanup: orders deletion like Soft, and also makes the target's
	// OnProjectDeleted run when the owning service is enabled for the project
	// but the target is not (the target owns what the owner works inside).
	Cleanup
)

// Edge is "the owning service depends on To".
type Edge struct {
	To   string
	Kind Kind
}

// Graph maps a service name to its dependencies. A dependency target need not
// be a key of the graph (registration order must not matter, ADR-0075
// Decision 2).
type Graph map[string][]Edge

// ErrCycle is returned when the graph contains a dependency cycle.
var ErrCycle = errors.New("svcgraph: dependency cycle")

// UnregisteredDependencyError reports a hard dependency with no registry entry.
type UnregisteredDependencyError struct{ Service string }

func (e *UnregisteredDependencyError) Error() string {
	return fmt.Sprintf("svcgraph: dependency %q is not a registered service", e.Service)
}

// Validate rejects a cycle over every edge, hard and soft (ADR-0075 Decision 5).
func (g Graph) Validate() error {
	const (
		visiting = 1
		done     = 2
	)
	mark := map[string]int{}
	var visit func(string) error
	visit = func(n string) error {
		switch mark[n] {
		case visiting:
			return fmt.Errorf("%w: through %q", ErrCycle, n)
		case done:
			return nil
		}
		mark[n] = visiting
		for _, e := range g[n] {
			if err := visit(e.To); err != nil {
				return err
			}
		}
		mark[n] = done
		return nil
	}
	for _, n := range sortedKeys(g) {
		if err := visit(n); err != nil {
			return err
		}
	}
	return nil
}

// DeletionStages returns the active services grouped into stages: dependents
// before their dependencies (reverse topological order), services within a
// stage independent of each other. Only edges whose both ends are active count
// (ADR-0075 Decision 5). Each stage is sorted for determinism.
func (g Graph) DeletionStages(active []string) ([][]string, error) {
	if err := g.Validate(); err != nil {
		return nil, err
	}
	isActive := make(map[string]bool, len(active))
	for _, s := range active {
		isActive[s] = true
	}
	// dependents[x] = active services that depend on active x; a service is
	// deletable once none of its dependents remain.
	remaining := make(map[string]int, len(isActive))
	for s := range isActive {
		remaining[s] += 0
		for _, e := range g[s] {
			if isActive[e.To] {
				remaining[e.To]++
			}
		}
	}
	var stages [][]string
	for len(remaining) > 0 {
		var stage []string
		for s, n := range remaining {
			if n == 0 {
				stage = append(stage, s)
			}
		}
		if len(stage) == 0 {
			return nil, ErrCycle
		}
		sort.Strings(stage)
		for _, s := range stage {
			delete(remaining, s)
			for _, e := range g[s] {
				if _, ok := remaining[e.To]; ok {
					remaining[e.To]--
				}
			}
		}
		stages = append(stages, stage)
	}
	return stages, nil
}

// EnableOrder returns the services to enable, dependencies first and target
// last, for EnableService(target): the transitive closure of hard
// dependencies that are OPT_IN (in optIn) and not yet enabled. ALWAYS_ON
// dependencies (not in optIn) are assumed enabled; soft edges are ignored. A
// hard dependency that is not in the graph fails with UnregisteredDependencyError.
func (g Graph) EnableOrder(target string, optIn, enabled map[string]bool) ([]string, error) {
	if err := g.Validate(); err != nil {
		return nil, err
	}
	var order []string
	seen := map[string]bool{}
	var visit func(string) error
	visit = func(n string) error {
		if seen[n] {
			return nil
		}
		seen[n] = true
		if _, ok := g[n]; !ok {
			return &UnregisteredDependencyError{Service: n}
		}
		for _, e := range g[n] {
			if e.Kind != Hard {
				continue
			}
			if _, ok := g[e.To]; ok && !optIn[e.To] {
				continue // ALWAYS_ON: already enabled
			}
			if err := visit(e.To); err != nil {
				return err
			}
		}
		if !enabled[n] {
			order = append(order, n)
		}
		return nil
	}
	if err := visit(target); err != nil {
		return nil, err
	}
	return order, nil
}

// BlockingDependents lists the enabled services that hard-depend on target;
// DisableService(target) must be refused while any exists (ADR-0075 Decision 4).
func (g Graph) BlockingDependents(target string, enabled map[string]bool) []string {
	var out []string
	for _, s := range sortedKeys(g) {
		if !enabled[s] {
			continue
		}
		for _, e := range g[s] {
			if e.To == target && e.Kind == Hard {
				out = append(out, s)
				break
			}
		}
	}
	return out
}

func sortedKeys(g Graph) []string {
	keys := make([]string, 0, len(g))
	for k := range g {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
