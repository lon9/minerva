package manifest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
)

// Entry is the planned outcome for one declared resource.
type Entry struct {
	Resolved Resolved
	// Live is the resource as it exists now, nil when it does not.
	Live   proto.Message
	Change Change
	// Release is the planned change of the image an Application runs, nil
	// when it has no declared release or already runs the image.
	Release  *ReleaseChange
	Warnings []string
	// Grants describes the access an IAM kind gives, or a changed workload inherits
	// from a Workload Identity (ADR-0180). It is part of Warnings too, and of
	// the plan hash.
	Grants []string
	// emptySecrets are the Secrets this entry refers to that the plan creates
	// without a value.
	emptySecrets []string
}

// Plan is what apply would do, in dependency order.
type Plan struct {
	Entries []Entry
	// Prune is what apply --prune would delete, nil without --prune.
	Prune []PruneEntry
	Notes []string
}

// WithPrune returns p listing pp's deletions.
func (p Plan) WithPrune(pp PrunePlan) Plan {
	p.Prune = pp.Entries
	return p
}

// refTargetID is the id field of the kinds a refs key can point at.
var refTargetID = map[Kind]string{
	KindTopic:       "topic_id",
	KindApplication: "application_id",
	KindFunction:    "function_id",
	KindKV:          "kv_store_id",
	KindDatabase:    "database_id",
	KindVolume:      "volume_id",
	KindJob:         "job_id",

	KindServiceAccount: "service_account_id",
	KindRole:           "role_id",
}

// dataBearing kinds lose stored data when they are deleted and recreated.
var dataBearing = map[Kind]bool{KindVolume: true, KindDatabase: true, KindKV: true, KindTopic: true, KindSubscription: true, KindBucket: true, KindSecret: true}

// BuildPlan compares every declared resource with its live counterpart. rs
// must be in dependency order (see Order) so a reference to a resource of the
// same manifest is planned before its referrer. A reference to a resource
// that is declared but still to be created leaves its id empty; one that is
// not declared must exist already.
func BuildPlan(ctx context.Context, f Finder, rs []Resolved, mark Marking) (Plan, error) {
	plan := Plan{}
	planned := map[string]Entry{}
	if err := refuseRepeatedGrants(rs); err != nil {
		return Plan{}, err
	}
	for _, res := range rs {
		refIDs, err := refIDsFor(ctx, f, res, planned)
		if err != nil {
			return Plan{}, err
		}
		named, err := withTargetIDs(ctx, f, res, planned)
		if err != nil {
			return Plan{}, fmt.Errorf("%s %q: %w", res.Kind, res.Metadata.Name, err)
		}
		res = named
		live, err := f.Find(ctx, res, refIDs)
		if err != nil {
			return Plan{}, err
		}
		if err := refuseDeleting(res, live); err != nil {
			return Plan{}, err
		}
		if err := refuseForeign(res, live, mark); err != nil {
			return Plan{}, err
		}
		res = mark.Apply(res, live)
		change, err := CompareDeclared(res.Spec, live, res.Declared)
		if err != nil {
			return Plan{}, fmt.Errorf("%s %q: %w", res.Kind, res.Metadata.Name, err)
		}
		e := Entry{Resolved: res, Live: live, Change: change, Warnings: warningsFor(res.Kind, change, res.Spec, live)}
		if w := secretCopyWarning(res.Spec, change); w != "" {
			e.Warnings = append(e.Warnings, w)
		}
		e.emptySecrets = emptySecrets(res, change, planned)
		for _, name := range e.emptySecrets {
			e.Warnings = append(e.Warnings, fmt.Sprintf("Secret %q is created empty by this apply, so this Config fails until it has a value: give it a value, then apply again", name))
		}
		if w := mark.otherManagerWarning(res, live); w != "" {
			e.Warnings = append(e.Warnings, w)
		}
		if e.Release, err = planRelease(ctx, f, res, live, change, planned); err != nil {
			return Plan{}, fmt.Errorf("%s %q: %w", res.Kind, res.Metadata.Name, err)
		}
		plan.Entries = append(plan.Entries, e)
		planned[nodeKey(res.Kind, res.Metadata.Project, res.Metadata.Environment, res.Metadata.Name)] = e
	}
	accounts := accountCache{}
	if err := refuseBoundElsewhere(ctx, f, &plan, planned, accounts); err != nil {
		return Plan{}, err
	}
	if err := describeGrants(ctx, f, &plan, planned); err != nil {
		return Plan{}, err
	}
	if err := describeInheritedAccess(ctx, f, &plan, planned, accounts); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

// planRelease compares the declared release with the one running. A replaced
// Application starts from nothing. A Config that the manifest is about to
// change will run a revision that does not exist yet, so the release is a
// change whatever runs now.
func planRelease(ctx context.Context, f Finder, res Resolved, live proto.Message, c Change, planned map[string]Entry) (*ReleaseChange, error) {
	if res.Release == nil {
		return nil, nil
	}
	rf, ok := f.(ReleaseFinder)
	if !ok {
		return nil, errors.New("release cannot be planned: the finder cannot read releases")
	}
	var current *CurrentRelease
	if live != nil && c.Action != ActionReplace {
		if app, ok := live.(*applicationv1.Application); ok && app.GetAutoBuild().GetEnabled() {
			return nil, fmt.Errorf("%s %q has auto build enabled: it releases its own Builds, so remove release from the manifest or disable auto build", res.Kind, res.Metadata.Name)
		}
		id, err := idOf(live, "application_id")
		if err != nil {
			return nil, err
		}
		if current, err = rf.CurrentRelease(ctx, res, id, activeReleaseOf(live)); err != nil {
			return nil, fmt.Errorf("read current release: %w", err)
		}
	}
	revision, pending, err := configRevisionFor(ctx, f, res, res.Release.ConfigRef, planned)
	if err != nil {
		return nil, err
	}
	change := newReleaseChange(res.Release.Image, current)
	if !pending {
		spec := *res.Release
		spec.ConfigRef = revision
		if change = releaseChange(spec, current); change != nil {
			change.ConfigRevision = revision
		}
	}
	if change != nil {
		if err := requireWebPort(res, live); err != nil {
			return nil, err
		}
	}
	return change, nil
}

// requireWebPort refuses a release of a web Application that names no port to
// route to. The server would refuse the Release only after every other
// resource had been written. A replacement takes its kind from the manifest.
func requireWebPort(res Resolved, live proto.Message) error {
	spec, _ := res.Spec.(*applicationv1.CreateApplicationRequest)
	kind := spec.GetKind()
	if app, ok := live.(*applicationv1.Application); ok && kind == applicationv1.ApplicationKind_APPLICATION_KIND_UNSPECIFIED {
		kind = app.GetKind()
	}
	if kind == applicationv1.ApplicationKind_APPLICATION_KIND_WORKER {
		return nil
	}
	if port := res.Release.Container.GetPort(); port < 1 || port > maxPort {
		return fmt.Errorf("release.container.port (1-%d) is required to release a web Application", maxPort)
	}
	return nil
}

// maxPort is the highest TCP port number.
const maxPort = 65535

// refIDsFor maps each refs key of res to the id of its target, empty when the
// target is declared in the manifest and does not exist yet.
func refIDsFor(ctx context.Context, f Finder, res Resolved, planned map[string]Entry) (map[string]string, error) {
	if len(res.Refs) == 0 {
		return nil, nil
	}
	ids := make(map[string]string, len(res.Refs))
	for key, name := range res.Refs {
		if err := refuseUndeclared(ctx, f, res, kinds[res.Kind].refs[key], name, planned); err != nil {
			return nil, err
		}
		id, _, err := targetID(ctx, f, res, kinds[res.Kind].refs[key], name, planned)
		if err != nil {
			return nil, err
		}
		ids[key] = id
	}
	return ids, nil
}

// targetID returns the id of the target (kind, name) in res's scope. pending is
// true, with an empty id, when the manifest declares the target and it does not
// exist yet. A target that is neither declared nor existing is an error.
func targetID(ctx context.Context, f Finder, res Resolved, target Kind, name string, planned map[string]Entry) (id string, pending bool, err error) {
	env := res.Metadata.Environment
	if kinds[target].projectScoped {
		env = ""
	}
	live := proto.Message(nil)
	if e, declared := planned[nodeKey(target, res.Metadata.Project, env, name)]; declared {
		if live = e.Live; live == nil {
			return "", true, nil
		}
	} else {
		if live, err = f.Find(ctx, refProbe(res, target, name), nil); err != nil {
			return "", false, err
		}
		if live == nil {
			return "", false, fmt.Errorf("%s %q refers to %s %q, which is neither in the manifest nor existing", res.Kind, res.Metadata.Name, target, name)
		}
	}
	lm := live.ProtoReflect()
	fd := lm.Descriptor().Fields().ByName(protoreflect.Name(refTargetID[target]))
	if fd == nil {
		return "", false, fmt.Errorf("%s has no id field %q", target, refTargetID[target])
	}
	return lm.Get(fd).String(), false, nil
}

// refProbe is the minimal Resolved that lets a Finder look up the target of
// one of res's references in res's scope.
func refProbe(res Resolved, target Kind, name string) Resolved {
	env := res.Metadata.Environment
	if kinds[target].projectScoped {
		env = ""
	}
	probe := Resolved{
		Kind: target, Metadata: Metadata{Name: name, Project: res.Metadata.Project, Environment: env},
		ProjectID: res.ProjectID,
	}
	// The Environment may come from --environment rather than the metadata, so
	// it is the resolver's answer that carries over, not metadata.environment.
	if !kinds[target].projectScoped {
		probe.EnvironmentID = res.EnvironmentID
		probe.EnvironmentPending = res.EnvironmentPending
	}
	return probe
}

// secretCopyWarning names the secrets a new Config revision would copy: whoever confirms the
// plan must see them, as the manifest may not be their own.
func secretCopyWarning(desired proto.Message, c Change) string {
	cfg, ok := desired.(*configv1.CreateConfigRevisionRequest)
	if !ok || c.Action == ActionNone || len(cfg.GetSecretRefs()) == 0 {
		return ""
	}
	refs := make([]string, len(cfg.GetSecretRefs()))
	for i, r := range cfg.GetSecretRefs() {
		refs[i] = fmt.Sprintf("%s <- secret %s version %d", r.GetName(), r.GetSecret(), r.GetVersion())
	}
	return "copies secrets into environment variables of the workloads that use it: " + strings.Join(refs, ", ")
}

// emptySecrets are the Secrets this apply creates and res refers to: a new
// Secret holds no version, so a Config cannot copy it yet.
func emptySecrets(res Resolved, c Change, planned map[string]Entry) []string {
	if c.Action == ActionNone {
		return nil
	}
	var names []string
	for _, name := range referencedSecrets(res.Spec) {
		e, declared := planned[nodeKey(KindSecret, res.Metadata.Project, "", name)]
		if declared && e.Live == nil {
			names = append(names, name)
		}
	}
	return names
}

// SecretRef names a Secret of a Project.
type SecretRef struct{ ProjectID, Name string }

// EmptySecrets are the Secrets that have to be given a value before the plan
// can be applied in full.
func (p Plan) EmptySecrets() []SecretRef {
	var refs []SecretRef
	for _, e := range p.Entries {
		for _, name := range e.emptySecrets {
			refs = append(refs, SecretRef{ProjectID: e.Resolved.ProjectID, Name: name})
		}
	}
	slices.SortFunc(refs, func(a, b SecretRef) int {
		return cmp.Or(strings.Compare(a.ProjectID, b.ProjectID), strings.Compare(a.Name, b.Name))
	})
	return slices.Compact(refs)
}

func warningsFor(kind Kind, c Change, desired, live proto.Message) []string {
	var ws []string
	switch c.Action {
	case ActionReplace:
		w := fmt.Sprintf("immutable field changed (%s): apply must replace it by deleting and recreating", strings.Join(c.Immutable, ", "))
		if dataBearing[kind] {
			w += "; its stored data is lost"
		}
		ws = append(ws, w)
	case ActionUpdate:
		if kind == KindKV && slices.ContainsFunc(c.Paths, func(p string) bool { return p == "plan" || p == "eviction_policy" }) {
			ws = append(ws, "changing the plan or eviction policy recreates the Pod and empties the store")
		}
		if kind == KindTopic && loweredAny(c.Paths, desired, live, "retention_seconds", "max_bytes") {
			ws = append(ws, "lowering retention or size limits makes the server discard messages beyond the new limit")
		}
	}
	return ws
}

// loweredAny reports whether one of the integer fields named in paths (and in
// fields) is declared below the value the live resource holds.
func loweredAny(paths []string, desired, live proto.Message, fields ...string) bool {
	if desired == nil || live == nil {
		return false
	}
	for _, f := range fields {
		if !slices.Contains(paths, f) {
			continue
		}
		want := desired.ProtoReflect().Descriptor().Fields().ByName(protoreflect.Name(f))
		have := live.ProtoReflect().Descriptor().Fields().ByName(protoreflect.Name(f))
		if want == nil || have == nil {
			continue
		}
		if desired.ProtoReflect().Get(want).Int() < live.ProtoReflect().Get(have).Int() {
			return true
		}
	}
	return false
}

// HasChanges reports whether apply would do anything.
func (p Plan) HasChanges() bool {
	return len(p.Prune) > 0 || slices.ContainsFunc(p.Entries, func(e Entry) bool { return e.Change.Action != ActionNone || e.Release != nil })
}

// Summary counts entries per action.
func (p Plan) Summary() map[Action]int {
	counts := map[Action]int{ActionCreate: 0, ActionUpdate: 0, ActionReplace: 0, ActionNone: 0}
	for _, e := range p.Entries {
		counts[e.effectiveAction()]++
	}
	return counts
}

var actionSymbol = map[Action]string{ActionCreate: "+", ActionUpdate: "~", ActionReplace: "-/+", ActionNone: "="}

func detail(e Entry) string {
	var parts []string
	switch c := e.Change; c.Action {
	case ActionUpdate:
		parts = append(parts, strings.Join(c.Paths, ", "))
	case ActionReplace:
		parts = append(parts, "immutable: "+strings.Join(c.Immutable, ", "))
	}
	if e.Release != nil {
		parts = append(parts, "release "+e.Release.To)
	}
	return strings.Join(parts, "; ")
}

// effectiveAction is the symbol-worthy action: a release alone updates.
func (e Entry) effectiveAction() Action {
	if e.Change.Action == ActionNone && e.Release != nil {
		return ActionUpdate
	}
	return e.Change.Action
}

// printable escapes control characters. A plan is read by the person approving
// it, and much of it comes from the manifest or from other people's resources.
func printable(s string) string {
	if !hasControl(s) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) {
			q := strconv.QuoteRune(r)
			b.WriteString(q[1 : len(q)-1])
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// WriteTable prints the plan for a person.
func (p Plan) WriteTable(w io.Writer) error {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "\tKIND\tNAME\tENVIRONMENT\tCHANGE")
	for _, e := range p.Entries {
		m := e.Resolved.Metadata
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", actionSymbol[e.effectiveAction()], e.Resolved.Kind, printable(m.Name), printable(m.Environment), printable(detail(e)))
	}
	for _, d := range p.Prune {
		m := d.Resolved.Metadata
		change := "not in the manifest"
		if len(d.Children) > 0 {
			change += "; also deletes " + strings.Join(d.Children, ", ")
		}
		fmt.Fprintf(tw, "-\t%s\t%s\t%s\t%s\n", d.Resolved.Kind, printable(m.Name), printable(m.Environment), printable(change))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	for _, e := range p.Entries {
		for _, warn := range e.Warnings {
			fmt.Fprintf(w, "! %s %q: %s\n", e.Resolved.Kind, e.Resolved.Metadata.Name, printable(warn))
		}
	}
	s := p.Summary()
	fmt.Fprintf(w, "\nPlan: %d to create, %d to update, %d to replace, %d unchanged", s[ActionCreate], s[ActionUpdate], s[ActionReplace], s[ActionNone])
	if len(p.Prune) > 0 {
		fmt.Fprintf(w, ", %d to delete", len(p.Prune))
	}
	fmt.Fprintln(w, ".")
	for _, n := range p.Notes {
		fmt.Fprintf(w, "Note: %s\n", printable(n))
	}
	return nil
}

type jsonEntry struct {
	Action      Action         `json:"action"`
	Release     *ReleaseChange `json:"release,omitempty"`
	Kind        Kind           `json:"kind"`
	Name        string         `json:"name"`
	Project     string         `json:"project,omitempty"`
	Environment string         `json:"environment,omitempty"`
	Paths       []string       `json:"paths,omitempty"`
	Immutable   []string       `json:"immutable,omitempty"`
	Warnings    []string       `json:"warnings,omitempty"`
}

// WriteJSON prints the plan for tools.
func (p Plan) WriteJSON(w io.Writer) error {
	out := struct {
		Summary map[Action]int `json:"summary"`
		Entries []jsonEntry    `json:"entries"`
		Notes   []string       `json:"notes"`
	}{Summary: p.Summary(), Entries: make([]jsonEntry, 0, len(p.Entries)), Notes: p.Notes}
	for _, e := range p.Entries {
		m := e.Resolved.Metadata
		out.Entries = append(out.Entries, jsonEntry{
			Action: e.effectiveAction(), Release: e.Release, Kind: e.Resolved.Kind, Name: m.Name, Project: m.Project, Environment: m.Environment,
			Paths: e.Change.Paths, Immutable: e.Change.Immutable, Warnings: e.Warnings,
		})
	}
	for _, d := range p.Prune {
		m := d.Resolved.Metadata
		out.Entries = append(out.Entries, jsonEntry{Action: ActionDelete, Kind: d.Resolved.Kind, Name: m.Name, Environment: m.Environment})
	}
	if len(p.Prune) > 0 {
		out.Summary[ActionDelete] = len(p.Prune)
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

// HoldsData reports whether deleting a resource of this kind loses stored
// data, so that replacing it needs extra confirmation.
func (k Kind) HoldsData() bool { return dataBearing[k] }

// DeleteNeedsName reports whether deleting a resource of this kind is
// confirmed by typing its name: the data-bearing kinds, and an Environment,
// which takes its Config, Secrets and everything inside with it.
func (k Kind) DeleteNeedsName() bool { return k.HoldsData() || k == KindEnvironment }
