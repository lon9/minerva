package manifest

import (
	"context"
	"fmt"

	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
)

// configRevisionFor resolves the Config a release names (release.configRef) to
// the revision it runs: the Config's newest revision. A Config that the manifest
// is about to change has no such revision yet, so the release is pending and
// counts as a change whatever runs now. planned is nil when apply is writing.
func configRevisionFor(ctx context.Context, f Finder, res Resolved, name string, planned map[string]Entry) (revision string, pending bool, err error) {
	if name == "" {
		return "", false, nil
	}
	entry, declared := planned[nodeKey(KindConfig, res.Metadata.Project, res.Metadata.Environment, name)]
	if declared && entry.Change.Action != ActionNone {
		return "", true, nil
	}
	live, err := f.Find(ctx, configTargetOf(res, name), nil)
	if err != nil {
		return "", false, fmt.Errorf("find config %q: %w", name, err)
	}
	rev, ok := live.(*configv1.ConfigRevision)
	if !ok {
		return "", false, fmt.Errorf("release.configRef %q: no Config of that name in this Environment (give the Config's name, not a revision name)", name)
	}
	return rev.GetName(), false, nil
}

// resolvedRelease returns res's declared release with its Config name replaced
// by the revision it runs. apply writes a Config before the Application that
// releases it (see Order), so the revision exists by the time this runs.
func (a *applier) resolvedRelease(ctx context.Context, res Resolved) (ReleaseSpec, error) {
	revision, _, err := configRevisionFor(ctx, a.f, res, res.Release.ConfigRef, nil)
	if err != nil {
		return ReleaseSpec{}, err
	}
	spec := *res.Release
	spec.ConfigRef = revision
	return spec, nil
}

// configTargetOf is the Config named name in res's Environment, as a resource
// to look up.
func configTargetOf(res Resolved, name string) Resolved {
	return Resolved{
		Resource: Resource{
			Kind:     KindConfig,
			Metadata: Metadata{Name: name, Project: res.Metadata.Project, Environment: res.Metadata.Environment},
		},
		ProjectID:          res.ProjectID,
		EnvironmentID:      res.EnvironmentID,
		EnvironmentPending: res.EnvironmentPending,
	}
}
