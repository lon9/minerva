package ai

import (
	"context"
	"fmt"
	"strings"

	"github.com/lon9/minerva/sdk/go/manifest"

	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
)

// ManifestBackends builds the read side of a plan for one caller. It has no
// write side: a ManifestChecker can never apply anything.
type ManifestBackends interface {
	ForToken(ctx context.Context, token string) (manifest.Lookup, manifest.Finder, func(), error)
}

// CheckResult is the outcome of validating a manifest.
type CheckResult struct {
	Valid  bool
	Errors []string
	Plan   []*aiv1.DesignPlanEntry
}

// ManifestChecker runs Parse, Resolve, Order and BuildPlan for one project.
type ManifestChecker struct{ backends ManifestBackends }

// NewManifestChecker returns a ManifestChecker.
func NewManifestChecker(b ManifestBackends) *ManifestChecker { return &ManifestChecker{backends: b} }

// Check validates manifestYAML against projectID (and environmentID when set)
// with the caller's token. A problem with the manifest is returned in the
// result; only a failure to reach the backends is an error.
func (c *ManifestChecker) Check(ctx context.Context, token, projectID, environmentID, manifestYAML string) (CheckResult, error) {
	if strings.TrimSpace(manifestYAML) == "" {
		return invalidResult("the manifest is empty"), nil
	}
	resources, err := manifest.Parse(strings.NewReader(manifestYAML))
	if err != nil {
		return invalidResult(err.Error()), nil
	}
	if len(resources) == 0 {
		return invalidResult("the manifest declares no resources"), nil
	}
	// The scope is fixed to the request's project: a manifest may not pick one.
	for _, r := range resources {
		if r.Metadata.Project != "" {
			return invalidResult(fmt.Sprintf("document %d: metadata.project must be left unset; the project is fixed by the request", r.Document)), nil
		}
	}
	// A design does not decide who may do what (ADR-0180): a person writes that.
	for _, r := range resources {
		if r.Kind.GrantsAccess() {
			return invalidResult(fmt.Sprintf("document %d: %s grants access, which a design cannot declare", r.Document, r.Kind)), nil
		}
	}
	lookup, finder, release, err := c.backends.ForToken(ctx, token)
	if err != nil {
		return CheckResult{}, err
	}
	defer release()
	resolved, err := manifest.Resolve(ctx, lookup, resources, manifest.Scope{Project: projectID, Environment: environmentID})
	if err != nil {
		return invalidResult(err.Error()), nil
	}
	ordered, err := orderResolved(resources, resolved)
	if err != nil {
		return invalidResult(err.Error()), nil
	}
	plan, err := manifest.BuildPlan(ctx, manifest.AbsentWhenDisabled(finder), ordered, manifest.Marking{})
	if err != nil {
		return invalidResult(err.Error()), nil
	}
	out := CheckResult{Valid: true}
	for _, e := range plan.Entries {
		out.Plan = append(out.Plan, &aiv1.DesignPlanEntry{
			Kind: string(e.Resolved.Kind), Name: e.Resolved.Metadata.Name, Action: planAction(e.Change.Action),
		})
	}
	return out, nil
}

// orderResolved puts the resolved resources in dependency order.
func orderResolved(resources []manifest.Resource, resolved []manifest.Resolved) ([]manifest.Resolved, error) {
	ordered, err := manifest.Order(resources)
	if err != nil {
		return nil, err
	}
	byDoc := make(map[int]manifest.Resolved, len(resolved))
	for _, r := range resolved {
		byDoc[r.Document] = r
	}
	out := make([]manifest.Resolved, 0, len(ordered))
	for _, o := range ordered {
		out = append(out, byDoc[o.Document])
	}
	return out, nil
}

func planAction(a manifest.Action) string {
	if a == manifest.ActionNone {
		return "noop"
	}
	return string(a)
}

func invalidResult(msg string) CheckResult {
	return CheckResult{Errors: strings.Split(strings.TrimSpace(msg), "\n")}
}
