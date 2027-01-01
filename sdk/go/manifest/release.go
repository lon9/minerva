package manifest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	releasev1 "github.com/lon9/minerva/proto/paas/release/v1"
	"github.com/lon9/minerva/sdk/go/status"
)

// ReleaseSpec is an Application's declared release (ADR-0130 decision 15): a
// digest-pinned external image, run as a new Release when it differs from the
// current one and promoted so it takes the Application's traffic. Builds from source are not declared here.
type ReleaseSpec struct {
	// Image is the external image reference, pinned by digest (ADR-0088).
	Image string
	// ConfigRef names a Config of the Environment in a manifest; apply runs the
	// Release on the Config's newest revision, so it is resolved to that
	// revision's name before comparing or releasing. Empty means none.
	ConfigRef string
	// Rollout is optional; the server defaults to a rolling update.
	Rollout *releasev1.RolloutStrategy
	// Container is how the image runs (port, command, env, probes). A web
	// Application needs its port here; it is not compared against the current
	// Release, so changing it alone does not produce a new Release.
	Container *releasev1.Container
}

// CurrentRelease is what an Application runs: the Release it points at.
type CurrentRelease struct {
	Image     string
	ConfigRef string
}

// ReleaseChange is a planned change of the image an Application runs.
type ReleaseChange struct {
	From string `json:"from,omitempty"` // empty when nothing is released yet
	To   string `json:"to"`
	// ConfigRevision is the revision the release runs, empty when it names no
	// Config or the revision is only written by this plan. It is part of the
	// plan's identity: a newer revision is a different release.
	ConfigRevision string `json:"configRevision,omitempty"`
}

// ReleaseFinder is implemented by a Finder that can read the current Release.
type ReleaseFinder interface {
	// CurrentRelease returns the Release the Application points at
	// (activeReleaseID), nil when it points at none or that one failed. A
	// Release that was created and never promoted is not it.
	CurrentRelease(ctx context.Context, res Resolved, applicationID, activeReleaseID string) (*CurrentRelease, error)
}

// ReleaseExecutor is implemented by an Executor that can start a Release.
type ReleaseExecutor interface {
	// Release creates a Release of spec and promotes it.
	Release(ctx context.Context, res Resolved, applicationID string, spec ReleaseSpec) error
}

// releaseChange reports what releasing spec would change, nil if nothing.
// spec.ConfigRef is a ConfigRevision name already resolved by the caller; an
// empty one is not compared.
func releaseChange(spec ReleaseSpec, current *CurrentRelease) *ReleaseChange {
	if current != nil && current.Image == spec.Image && (spec.ConfigRef == "" || spec.ConfigRef == current.ConfigRef) {
		return nil
	}
	return newReleaseChange(spec.Image, current)
}

// activeReleaseOf is the id of the Release an Application points at.
func activeReleaseOf(application proto.Message) string {
	app, _ := application.(*applicationv1.Application)
	return app.GetActiveReleaseRef()
}

// newReleaseChange is the change of running image, from what is running now.
func newReleaseChange(image string, current *CurrentRelease) *ReleaseChange {
	c := &ReleaseChange{To: image}
	if current != nil {
		c.From = current.Image
	}
	return c
}

func parseRelease(v any, kind Kind) (*ReleaseSpec, error) {
	if v == nil {
		return nil, nil
	}
	if kind != KindApplication {
		return nil, errors.New("release is only allowed for Application")
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("release must be a mapping")
	}
	if err := onlyKeys(m, "release", "image", "configRef", "rolloutStrategy", "container"); err != nil {
		return nil, err
	}
	spec := &ReleaseSpec{}
	spec.Image, _ = m["image"].(string)
	spec.ConfigRef, _ = m["configRef"].(string)
	if spec.Image == "" {
		return nil, errors.New("release.image is required")
	}
	if !strings.Contains(spec.Image, "@sha256:") {
		return nil, fmt.Errorf("release.image %q must be pinned by digest (name@sha256:...)", spec.Image)
	}
	if raw, present := m["rolloutStrategy"]; present {
		spec.Rollout = &releasev1.RolloutStrategy{}
		if err := unmarshalJSONMap(raw, spec.Rollout); err != nil {
			return nil, fmt.Errorf("release.rolloutStrategy is invalid: %w", err)
		}
	}
	if raw, present := m["container"]; present {
		spec.Container = &releasev1.Container{}
		if err := unmarshalJSONMap(raw, spec.Container); err != nil {
			return nil, fmt.Errorf("release.container is invalid: %w", err)
		}
	}
	return spec, nil
}

// Defaults for waiting on the Build that wraps an external image.
const (
	defaultBuildWait     = 2 * time.Minute
	defaultBuildPollWait = time.Second
)

var _ ReleaseFinder = ClientFinder{}

// CurrentRelease implements ReleaseFinder. The image is that of the Build the
// Release runs. The status is not asked whether it was promoted: it lags
// behind the Application's reference.
func (f ClientFinder) CurrentRelease(ctx context.Context, res Resolved, applicationID, activeReleaseID string) (*CurrentRelease, error) {
	if applicationID == "" || activeReleaseID == "" || f.Release == nil || f.Build == nil {
		return nil, nil
	}
	p, e := res.ProjectID, res.EnvironmentID
	cur, err := f.Release.GetRelease(ctx, p, e, activeReleaseID)
	if grpcstatus.Code(err) == codes.NotFound {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get release %s: %w", activeReleaseID, err)
	}
	// A failed one is released again.
	if cur.GetStatus().GetPhase() == commonv1.ResourcePhase_RESOURCE_PHASE_FAILED {
		return nil, nil
	}
	b, err := f.Build.GetBuild(ctx, p, e, cur.GetBuildId())
	if err != nil {
		return nil, fmt.Errorf("get build %s: %w", cur.GetBuildId(), err)
	}
	return &CurrentRelease{Image: b.GetImageRef(), ConfigRef: cur.GetConfigRef()}, nil
}

var _ ReleaseExecutor = ClientExecutor{}

// Release implements ReleaseExecutor: it reuses a succeeded Build of the same
// external image or triggers one, waits for it, then creates the Release and
// promotes it. A Release left unpromoted by a failure stays so: the next apply
// creates and promotes another.
func (x ClientExecutor) Release(ctx context.Context, res Resolved, applicationID string, spec ReleaseSpec) error {
	p, e := res.ProjectID, res.EnvironmentID
	b, err := x.imageBuild(ctx, p, e, applicationID, spec.Image)
	if err != nil {
		return err
	}
	r, err := x.Releases.CreateRelease(ctx, &releasev1.CreateReleaseRequest{
		ProjectId: p, EnvironmentId: e, ApplicationId: applicationID,
		BuildId: b.GetBuildId(), ConfigRef: spec.ConfigRef, RolloutStrategy: spec.Rollout,
		Container: spec.Container,
	})
	if err != nil {
		return err
	}
	if _, err := x.Releases.PromoteRelease(ctx, p, e, r.GetReleaseId()); err != nil {
		return fmt.Errorf("promote release %s: %w", r.GetReleaseId(), err)
	}
	return nil
}

func (x ClientExecutor) imageBuild(ctx context.Context, p, e, applicationID, image string) (*buildv1.Build, error) {
	existing, err := collect(x.Build.ListBuilds(ctx, p, e, applicationID))
	if err != nil {
		return nil, fmt.Errorf("list builds: %w", err)
	}
	for _, b := range existing {
		if b.GetSource().GetExistingImage() == image && status.Available(b.GetStatus()) {
			return b, nil
		}
	}
	b, err := x.Build.TriggerBuild(ctx, &buildv1.TriggerBuildRequest{
		ProjectId: p, EnvironmentId: e, ApplicationId: applicationID,
		Source: &buildv1.BuildSource{Source: &buildv1.BuildSource_ExistingImage{ExistingImage: image}},
	})
	if err != nil {
		return nil, fmt.Errorf("trigger build: %w", err)
	}
	return x.awaitBuild(ctx, p, e, b)
}

func (x ClientExecutor) awaitBuild(ctx context.Context, p, e string, b *buildv1.Build) (*buildv1.Build, error) {
	wait, poll := x.BuildWait, x.BuildPoll
	if wait <= 0 {
		wait = defaultBuildWait
	}
	if poll <= 0 {
		poll = defaultBuildPollWait
	}
	deadline := time.Now().Add(wait)
	for {
		switch {
		case status.Available(b.GetStatus()):
			return b, nil
		case status.Settled(b.GetStatus()):
			return nil, fmt.Errorf("build %s did not succeed: %s", b.GetBuildId(), status.Summary(b.GetStatus()))
		}
		if !time.Now().Before(deadline) {
			return nil, fmt.Errorf("build %s did not finish within %s", b.GetBuildId(), wait)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(poll):
		}
		var err error
		if b, err = x.Build.GetBuild(ctx, p, e, b.GetBuildId()); err != nil {
			return nil, fmt.Errorf("get build: %w", err)
		}
	}
}

// unmarshalJSONMap fills msg from a YAML-decoded mapping, rejecting unknown fields.
func unmarshalJSONMap(raw any, msg proto.Message) error {
	body, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	return protojson.Unmarshal(body, msg)
}
