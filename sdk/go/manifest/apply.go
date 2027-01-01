package manifest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	rstatus "github.com/lon9/minerva/sdk/go/status"
)

const (
	// DefaultWaitTimeout bounds the wait on one dependency edge (ADR-0130
	// decision 14); the slowest measured edge (Topic to ACTIVE) took ~7s.
	DefaultWaitTimeout = 60 * time.Second
	// DefaultPollInterval is how often a pending dependency is looked up.
	DefaultPollInterval = 500 * time.Millisecond
	// maxAttempts bounds re-plans of one resource after a lost race.
	maxAttempts = 3
)

// Executor performs the writes of an apply. Reads go through the Finder.
type Executor interface {
	Create(ctx context.Context, req proto.Message) error
	Update(ctx context.Context, req proto.Message) error
	// Delete removes live, the existing counterpart of res, for a replacement.
	Delete(ctx context.Context, res Resolved, live proto.Message) error
}

// ApplyOptions tunes Apply.
type ApplyOptions struct {
	// AllowReplace permits deleting and recreating a resource whose
	// immutable field changed. Without it Apply refuses before any change.
	AllowReplace bool
	// WaitTimeout bounds the wait for one dependency to become ACTIVE.
	WaitTimeout  time.Duration
	PollInterval time.Duration
	// Prune deletes the resources the manager marked that the manifest no longer
	// declares, once everything else has been applied (ADR-0130 decision 16).
	Prune bool
	// PruneEnvironments also prunes Environments (needs Prune).
	PruneEnvironments bool
	// ForcePrune lifts the limit on deleting more than half of the managed
	// resources.
	ForcePrune bool
	// Marking records the manager label on what apply writes (ADR-0130
	// decision 16); the zero value writes no label.
	Marking Marking
	// ConfirmPlan, when set, is given the plan Apply built itself, before the
	// first write. An error stops the run with nothing changed, so a caller
	// can refuse a plan that differs from the one a person confirmed.
	ConfirmPlan func(Plan) error
	// BeforeResource, when set, is asked before each resource is started. An
	// error ends the run: this and the later resources are skipped.
	BeforeResource func(Resolved) error
	// OnOutcome, when set, is told each Outcome as soon as it is known.
	OnOutcome func(Outcome)
}

func (o ApplyOptions) withDefaults() ApplyOptions {
	if o.WaitTimeout <= 0 {
		o.WaitTimeout = DefaultWaitTimeout
	}
	if o.PollInterval <= 0 {
		o.PollInterval = DefaultPollInterval
	}
	return o
}

// Status is what happened to one resource.
type Status string

const (
	StatusCreated   Status = "created"
	StatusUpdated   Status = "updated"
	StatusReplaced  Status = "replaced"
	StatusUnchanged Status = "unchanged"
	// StatusDeleted: removed by --prune.
	StatusDeleted Status = "deleted"
	// StatusPending: a dependency was not ACTIVE within the wait; rerun to converge.
	StatusPending Status = "pending"
	StatusFailed  Status = "failed"
	// StatusSkipped: not attempted because an earlier resource stopped the run.
	StatusSkipped Status = "skipped"
)

// Outcome is the result for one declared resource.
type Outcome struct {
	Kind        Kind
	Name        string
	Environment string
	Status      Status
	// Message explains a pending outcome.
	Message string
	// Err is set for StatusFailed.
	Err error
}

// Result lists an Outcome per declared resource, in apply order.
type Result struct {
	Outcomes []Outcome
}

// ReplaceNotAllowedError reports resources that need a replacement when
// ApplyOptions.AllowReplace is off. Nothing was changed.
type ReplaceNotAllowedError struct {
	// Resources are "Kind name" entries.
	Resources []string
}

func (e *ReplaceNotAllowedError) Error() string {
	return fmt.Sprintf("immutable fields changed; replacing needs explicit permission (allow-replace): %s", strings.Join(e.Resources, ", "))
}

// Apply brings the cluster in line with rs, which must be in dependency order
// (see Order). It plans first and refuses replacements that are not allowed
// before touching anything. Each resource is then re-read just before its
// write, so a change made since the plan is respected; a lost race
// (AlreadyExists, ABORTED) re-plans that resource. A dependency that is not
// ACTIVE within the wait ends the run as pending, and any failure stops it:
// earlier writes are kept, never rolled back. The error is the first failure.
func Apply(ctx context.Context, f Finder, x Executor, rs []Resolved, opts ApplyOptions) (Result, error) {
	opts = opts.withDefaults()
	plan, err := BuildPlan(ctx, f, rs, opts.Marking)
	if err != nil {
		return Result{}, err
	}
	if opts.ConfirmPlan != nil {
		if err := opts.ConfirmPlan(plan); err != nil {
			return Result{}, err
		}
	}
	if err := requireReleaseSupport(f, x, rs); err != nil {
		return Result{}, err
	}
	if !opts.AllowReplace {
		if replacing := replacements(plan); len(replacing) > 0 {
			return Result{}, &ReplaceNotAllowedError{Resources: replacing}
		}
	}

	if opts.Prune {
		// Checked before any write: a prune that is refused must change nothing.
		pp, err := BuildPrune(ctx, f, rs, opts.Marking, PruneOptions{Environments: opts.PruneEnvironments})
		if err != nil {
			return Result{}, err
		}
		if err := pp.CheckLimit(opts.ForcePrune); err != nil {
			return Result{}, err
		}
	}

	a := &applier{f: f, x: x, opts: opts, envIDs: map[string]string{}}
	var result Result
	report := func(out Outcome) {
		result.Outcomes = append(result.Outcomes, out)
		if opts.OnOutcome != nil {
			opts.OnOutcome(out)
		}
	}
	skipFrom := func(i int) {
		for _, rest := range rs[i:] {
			report(outcomeOf(rest, StatusSkipped))
		}
	}
	for i, res := range rs {
		if opts.BeforeResource != nil {
			if err := opts.BeforeResource(res); err != nil {
				skipFrom(i)
				return result, err
			}
		}
		out := a.apply(ctx, res)
		report(out)
		if out.Status != StatusPending && out.Status != StatusFailed {
			continue
		}
		skipFrom(i + 1)
		return result, out.Err
	}
	if !opts.Prune {
		return result, nil
	}
	return a.pruneAfter(ctx, rs, result)
}

// pruneAfter lists the candidates again, since the apply may have changed what
// is live, and deletes them. The first failure is the returned error.
func (a *applier) pruneAfter(ctx context.Context, rs []Resolved, result Result) (Result, error) {
	pp, err := BuildPrune(ctx, a.f, rs, a.opts.Marking, PruneOptions{Environments: a.opts.PruneEnvironments})
	if err == nil {
		err = pp.CheckLimit(a.opts.ForcePrune)
	}
	if err != nil {
		return result, fmt.Errorf("prune: %w", err)
	}
	for _, out := range a.prune(ctx, pp) {
		result.Outcomes = append(result.Outcomes, out)
		if a.opts.OnOutcome != nil {
			a.opts.OnOutcome(out)
		}
		if err == nil {
			err = out.Err
		}
	}
	return result, err
}

func isNotFound(err error) bool { return status.Code(err) == codes.NotFound }

// requireReleaseSupport refuses, before any change, a manifest that declares
// a release the Finder or Executor cannot read or start.
func requireReleaseSupport(f Finder, x Executor, rs []Resolved) error {
	for _, res := range rs {
		if res.Release == nil {
			continue
		}
		_, canRead := f.(ReleaseFinder)
		_, canWrite := x.(ReleaseExecutor)
		if !canRead || !canWrite {
			return fmt.Errorf("%s %q declares a release, which this client cannot apply", res.Kind, res.Metadata.Name)
		}
	}
	return nil
}

func replacements(p Plan) []string {
	var out []string
	for _, e := range p.Entries {
		if e.Change.Action == ActionReplace {
			out = append(out, fmt.Sprintf("%s %s", e.Resolved.Kind, e.Resolved.Metadata.Name))
		}
	}
	return out
}

func outcomeOf(res Resolved, s Status) Outcome {
	return Outcome{Kind: res.Kind, Name: res.Metadata.Name, Environment: res.Metadata.Environment, Status: s}
}

type applier struct {
	f    Finder
	x    Executor
	opts ApplyOptions
	// envIDs maps "project/environment" to the id of an Environment that this
	// run created or found, for resources declared against it as pending.
	envIDs map[string]string
}

func (a *applier) apply(ctx context.Context, res Resolved) Outcome {
	res = a.withEnvironmentID(res)
	for range maxAttempts {
		out, retry := a.attempt(ctx, res)
		if !retry {
			return out
		}
	}
	return a.fail(res, fmt.Errorf("kept changing concurrently; gave up after %d attempts", maxAttempts))
}

func (a *applier) fail(res Resolved, err error) Outcome {
	out := outcomeOf(res, StatusFailed)
	out.Err = fmt.Errorf("%s %q: %w", res.Kind, res.Metadata.Name, err)
	return out
}

// attempt plans and writes one resource; retry is true after a lost race.
func (a *applier) attempt(ctx context.Context, res Resolved) (out Outcome, retry bool) {
	refIDs, pending, err := a.waitRefs(ctx, res)
	if err != nil {
		return a.fail(res, err), false
	}
	if pending != "" {
		out = outcomeOf(res, StatusPending)
		out.Message = pending
		return out, false
	}
	named, err := withTargetIDs(ctx, a.f, res, nil)
	if err != nil {
		return a.fail(res, err), false
	}
	res = named
	live, err := a.f.Find(ctx, res, refIDs)
	if err == nil {
		err = refuseDeleting(res, live)
	}
	if err != nil {
		return a.fail(res, err), false
	}
	if err := refuseForeign(res, live, a.opts.Marking); err != nil {
		return a.fail(res, err), false
	}
	res = a.opts.Marking.Apply(res, live)
	change, err := CompareDeclared(res.Spec, live, res.Declared)
	if err != nil {
		return a.fail(res, err), false
	}

	var done Status
	switch change.Action {
	case ActionNone:
		a.rememberEnvironment(res, live)
		if res.Release == nil {
			return outcomeOf(res, StatusUnchanged), false
		}
		return a.release(ctx, res, StatusUnchanged), false
	case ActionCreate:
		err = a.untilNamespaceReady(ctx, func() error { return a.create(ctx, res, refIDs) })
		done = StatusCreated
	case ActionUpdate:
		err = a.untilNamespaceReady(ctx, func() error { return a.update(ctx, res, live, change) })
		done = StatusUpdated
	case ActionReplace:
		if !a.opts.AllowReplace {
			return a.fail(res, &ReplaceNotAllowedError{Resources: []string{fmt.Sprintf("%s %s", res.Kind, res.Metadata.Name)}}), false
		}
		if err = a.x.Delete(ctx, res, live); err == nil {
			err = a.untilGone(ctx, res, refIDs)
		}
		if err == nil {
			err = a.untilNamespaceReady(ctx, func() error { return a.create(ctx, res, refIDs) })
		}
		done = StatusReplaced
	}
	if res.Kind == KindWorkloadIdentityBinding && status.Code(err) == codes.AlreadyExists {
		// A workload acts as one ServiceAccount: retrying cannot help when the
		// binding that holds it is another's.
		if found, findErr := a.f.Find(ctx, res, refIDs); findErr == nil && found == nil {
			return a.fail(res, errors.New("the workload is already bound to another ServiceAccount")), false
		}
	}
	if isRace(err) {
		return Outcome{}, true
	}
	if err != nil {
		return a.fail(res, err), false
	}
	a.rememberCreated(ctx, res)
	if res.Release != nil {
		return a.release(ctx, res, done), false
	}
	return outcomeOf(res, done), false
}

// release runs the declared release of an Application that was just written
// (or found unchanged) when it differs from what is running. The Application
// is read again for its id, which a create has only just assigned.
func (a *applier) release(ctx context.Context, res Resolved, done Status) Outcome {
	live, err := a.f.Find(ctx, res, nil)
	if err != nil || live == nil {
		if err == nil {
			err = errors.New("not found after write")
		}
		return a.fail(res, fmt.Errorf("read application for release: %w", err))
	}
	id, err := idOf(live, "application_id")
	if err != nil {
		return a.fail(res, err)
	}
	current, err := a.f.(ReleaseFinder).CurrentRelease(ctx, res, id, activeReleaseOf(live))
	if err != nil {
		return a.fail(res, fmt.Errorf("read current release: %w", err))
	}
	spec, err := a.resolvedRelease(ctx, res)
	if err != nil {
		return a.fail(res, err)
	}
	if releaseChange(spec, current) == nil {
		return outcomeOf(res, done)
	}
	if err := a.x.(ReleaseExecutor).Release(ctx, res, id, spec); err != nil {
		return a.fail(res, fmt.Errorf("release %s: %w", res.Release.Image, err))
	}
	if done == StatusUnchanged {
		done = StatusUpdated
	}
	out := outcomeOf(res, done)
	out.Message = "released " + res.Release.Image
	return out
}

func (a *applier) create(ctx context.Context, res Resolved, refIDs map[string]string) error {
	req, err := CreateRequest(res, refIDs)
	if err != nil {
		return err
	}
	return a.x.Create(ctx, req)
}

func (a *applier) update(ctx context.Context, res Resolved, live proto.Message, c Change) error {
	if res.Kind == KindConfig {
		// Revisions are immutable snapshots: a difference is a new revision.
		return a.create(ctx, res, nil)
	}
	req, err := UpdateRequest(res, live, c)
	if err != nil {
		return err
	}
	return a.x.Update(ctx, req)
}

// untilGone waits for a deleted resource to disappear. A kind whose delete is
// asynchronous would otherwise fail the replacement's Create with AlreadyExists.
// No kind needs it today: only Application and Subscription are replaced, and
// both delete synchronously. It gives up after
// WaitTimeout so a stuck deletion is reported instead of retried forever.
func (a *applier) untilGone(ctx context.Context, res Resolved, refIDs map[string]string) error {
	deadline := time.Now().Add(a.opts.WaitTimeout)
	for {
		live, err := a.f.Find(ctx, res, refIDs)
		if err != nil {
			return fmt.Errorf("check deletion: %w", err)
		}
		if live == nil {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("still exists after delete (waited %s)", a.opts.WaitTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(a.opts.PollInterval):
		}
	}
}

// untilNamespaceReady runs write, repeating it while the server says the
// Environment's namespace is not ready yet. A new Environment is returned
// before the Orchestrator has made its namespace, and only some kinds wait for
// it on the server. It gives up after the wait, returning the last error.
func (a *applier) untilNamespaceReady(ctx context.Context, write func() error) error {
	deadline := time.Now().Add(a.opts.WaitTimeout)
	for {
		err := write()
		if !isNamespaceNotReady(err) || !time.Now().Before(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(a.opts.PollInterval):
		}
	}
}

// isNamespaceNotReady matches the retryable "environment namespace is not
// ready" error that services return until the Orchestrator catches up.
func isNamespaceNotReady(err error) bool {
	return status.Code(err) == codes.Unavailable && strings.Contains(err.Error(), "namespace is not ready")
}

// isRace is a write that lost to a concurrent change and is worth a re-plan.
func isRace(err error) bool {
	c := status.Code(err)
	return c == codes.AlreadyExists || c == codes.Aborted
}

// waitRefs returns the ids of res's reference targets once each is ACTIVE.
// pending explains why not when a target stays non-ACTIVE past the wait.
func (a *applier) waitRefs(ctx context.Context, res Resolved) (ids map[string]string, pending string, err error) {
	if len(res.Refs) == 0 {
		return nil, "", nil
	}
	ids = make(map[string]string, len(res.Refs))
	for key, name := range res.Refs {
		target := kinds[res.Kind].refs[key]
		live, active, err := a.waitActive(ctx, refProbe(res, target, name))
		if err != nil {
			return nil, "", err
		}
		if live == nil {
			return nil, "", fmt.Errorf("%s %q does not exist", target, name)
		}
		if !active {
			return nil, fmt.Sprintf("%s %q is not active yet", target, name), nil
		}
		// A custom Role is bound only when this manager still owns it.
		role, isRole := live.(*iamv1.Role)
		if target == KindServiceAccount || isRole && role.GetType() == iamv1.RoleType_ROLE_TYPE_CUSTOM {
			if err := refuseForeign(refProbe(res, target, name), live, a.opts.Marking); err != nil {
				return nil, "", err
			}
		}
		id, err := idOf(live, refTargetID[target])
		if err != nil {
			return nil, "", err
		}
		ids[key] = id
	}
	return ids, "", nil
}

// waitActive polls until the probed resource is ACTIVE or the wait ends.
func (a *applier) waitActive(ctx context.Context, probe Resolved) (live proto.Message, active bool, err error) {
	deadline := time.Now().Add(a.opts.WaitTimeout)
	for {
		if live, err = a.f.Find(ctx, probe, nil); err != nil || live == nil || isActive(live) {
			return live, err == nil && live != nil, err
		}
		if !time.Now().Before(deadline) {
			return live, false, nil
		}
		select {
		case <-ctx.Done():
			return live, false, ctx.Err()
		case <-time.After(a.opts.PollInterval):
		}
	}
}

// isActive reports whether a resource a later one depends on is usable. Only
// Pub/Sub resources are waited for (Topic, Subscription: AVAILABLE once the
// convergence loop has created them, ADR-0136); every other kind is usable as
// soon as it exists, as before the common status.
func isActive(m proto.Message) bool {
	pm := m.ProtoReflect()
	if pm.Descriptor().ParentFile().Package() != "paas.pubsub.v1" {
		return true
	}
	fd := pm.Descriptor().Fields().ByName("status")
	if fd == nil || fd.Message() == nil {
		return true
	}
	st, ok := pm.Get(fd).Message().Interface().(*commonv1.ResourceStatus)
	return ok && rstatus.Available(st)
}

func idOf(m proto.Message, field string) (string, error) {
	pm := m.ProtoReflect()
	fd := pm.Descriptor().Fields().ByName(protoreflect.Name(field))
	if fd == nil {
		return "", fmt.Errorf("%s has no id field %q", pm.Descriptor().Name(), field)
	}
	return pm.Get(fd).String(), nil
}

// withEnvironmentID completes a resource declared against an Environment
// that this run has since created.
func (a *applier) withEnvironmentID(res Resolved) Resolved {
	if !res.EnvironmentPending || res.Metadata.Environment == "" {
		return res
	}
	if id, ok := a.envIDs[res.Metadata.Project+"/"+res.Metadata.Environment]; ok {
		res.EnvironmentID, res.EnvironmentPending = id, false
	}
	return res
}

func (a *applier) rememberEnvironment(res Resolved, live proto.Message) {
	if res.Kind != KindEnvironment || live == nil {
		return
	}
	if id, err := idOf(live, "environment_id"); err == nil {
		a.envIDs[res.Metadata.Project+"/"+res.Metadata.Name] = id
	}
}

// rememberCreated records the id of an Environment just written.
func (a *applier) rememberCreated(ctx context.Context, res Resolved) {
	if res.Kind != KindEnvironment {
		return
	}
	if live, err := a.f.Find(ctx, res, nil); err == nil {
		a.rememberEnvironment(res, live)
	}
}
