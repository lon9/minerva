package manifest

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// identityUnchecked is the warning of a change whose workload's Workload
// Identity could not be read.
func (n newRun) identityUnchecked() string {
	return fmt.Sprintf("the access %s runs with could not be checked: if a ServiceAccount is bound to this %s, %s uses it", n.change, n.kind, n.what)
}

// newRun is an existing workload that is about to run something else.
type newRun struct {
	kind    Kind
	idField string
	change  string // what the plan does to it
	what    string // what will run
}

// newRunOf reports whether applying e makes an existing workload run something
// else. A Function's code is not declared in a manifest.
func newRunOf(e Entry) (newRun, bool) {
	switch {
	case e.Live == nil || e.Change.Action == ActionReplace:
	case e.Release != nil:
		return newRun{KindApplication, "application_id", "this release", "the new image"}, true
	case e.Resolved.Kind == KindJob && slices.ContainsFunc(e.Change.Paths, changesWhatAJobRuns):
		return newRun{KindJob, "job_id", "the changed Job", "the changed Job"}, true
	}
	return newRun{}, false
}

func changesWhatAJobRuns(path string) bool {
	return path == "settings.build_id" || path == "settings.config_ref" || strings.HasPrefix(path, "settings.container.")
}

// boundAccount is a ServiceAccount and the Kubernetes subjects bound to it.
type boundAccount struct {
	account  *iamv1.ServiceAccount
	subjects []string
}

func (a boundAccount) binds(environmentID, workloadID string) bool {
	return slices.ContainsFunc(a.subjects, func(s string) bool { return subjectNames(s, environmentID, workloadID) })
}

// accountCache is boundAccounts by Project id, read once per plan.
type accountCache map[string][]boundAccount

func (c accountCache) of(ctx context.Context, reader GrantReader, projectID string) ([]boundAccount, error) {
	if accounts, ok := c[projectID]; ok {
		return accounts, nil
	}
	accounts, err := boundAccounts(ctx, reader, projectID)
	if err != nil {
		return nil, err
	}
	c[projectID] = accounts
	return accounts, nil
}

// describeInheritedAccess records on each change of what an existing workload
// runs the access it gets from the Workload Identity already bound to it. It
// runs for every manifest, not only those declaring IAM kinds. Releasing and
// updating a Job need no IAM permission, so not being allowed to read it is a
// warning.
func describeInheritedAccess(ctx context.Context, f Finder, p *Plan, planned map[string]Entry, accounts accountCache) error {
	reader, _ := f.(GrantReader)
	for i := range p.Entries {
		e := &p.Entries[i]
		run, ok := newRunOf(*e)
		if !ok {
			continue
		}
		lines, err := inheritedAccess(ctx, f, reader, *e, run, planned, accounts)
		switch {
		case uncheckable(err):
			e.Warnings = append(e.Warnings, run.identityUnchecked())
		case err != nil:
			return fmt.Errorf("%s %q: read Workload Identity: %w", e.Resolved.Kind, e.Resolved.Metadata.Name, err)
		default:
			e.Grants = append(e.Grants, lines...)
			e.Warnings = append(e.Warnings, lines...)
		}
	}
	return nil
}

// uncheckable reports whether err says Workload Identity cannot be read here.
// Unimplemented: this install serves no Workload Identity calls.
func uncheckable(err error) bool {
	return errors.Is(err, errNoGrantReader) || unreadable(err) || grpcstatus.Code(err) == codes.Unimplemented
}

// refuseBoundElsewhere stops at a binding of an existing workload that already
// acts as another ServiceAccount: it can act as one only (ADR-0063), so the
// apply would fail there, after writing what comes before.
func refuseBoundElsewhere(ctx context.Context, f Finder, p *Plan, planned map[string]Entry, accounts accountCache) error {
	reader, ok := f.(GrantReader)
	if !ok {
		return nil // describeGrants refuses the manifest
	}
	for i := range p.Entries {
		e := &p.Entries[i]
		if e.Resolved.Kind != KindWorkloadIdentityBinding || e.Live != nil {
			continue
		}
		err := boundElsewhere(ctx, reader, e.Resolved, planned, accounts)
		switch {
		case uncheckable(err):
			e.Warnings = append(e.Warnings, "whether this workload is already bound to another ServiceAccount could not be checked: if it is, the apply fails here")
		case err != nil:
			return fmt.Errorf("%s %q: %w", e.Resolved.Kind, e.Resolved.Metadata.Name, err)
		}
	}
	return nil
}

func boundElsewhere(ctx context.Context, reader GrantReader, res Resolved, planned map[string]Entry, accounts accountCache) error {
	for _, key := range workloadRefs {
		name := res.Refs[key]
		if name == "" {
			continue
		}
		kind := kinds[res.Kind].refs[key]
		workload := planned[nodeKey(kind, res.Metadata.Project, refProbe(res, kind, name).Metadata.Environment, name)]
		if workload.Live == nil || workload.Change.Action == ActionReplace {
			return nil // it gets a new id, which nothing is bound to
		}
		id, err := idOf(workload.Live, key+"_id")
		if err != nil {
			return err
		}
		bound, err := accounts.of(ctx, reader, res.ProjectID)
		if err != nil {
			return err
		}
		for _, a := range bound {
			if a.binds(res.EnvironmentID, id) {
				return fmt.Errorf("%s %q is already bound to ServiceAccount %q, and can act as one only: delete that binding first", kind, name, a.account.GetName())
			}
		}
	}
	return nil
}

func inheritedAccess(ctx context.Context, f Finder, reader GrantReader, e Entry, run newRun, planned map[string]Entry, cache accountCache) ([]string, error) {
	if reader == nil {
		return nil, errNoGrantReader
	}
	res := e.Resolved
	workloadID, err := idOf(e.Live, run.idField)
	if err != nil {
		return nil, err
	}
	accounts, err := cache.of(ctx, reader, res.ProjectID)
	if err != nil {
		return nil, err
	}
	g := grants{f: f, reader: reader, planned: planned}
	var lines []string
	for _, a := range accounts {
		if !a.binds(res.EnvironmentID, workloadID) {
			continue
		}
		name := a.account.GetName()
		lines = append(lines, fmt.Sprintf("%s runs as ServiceAccount %q, already bound to this %s, with every Role it holds", run.what, name, run.kind))
		held, err := g.inheritedRoles(ctx, res, a.account.GetServiceAccountId())
		if err != nil {
			return nil, err
		}
		lines = append(lines, held...)
		lines = append(lines, fmt.Sprintf("what other Projects give ServiceAccount %q is not shown", name))
	}
	return lines, nil
}

// unreadable reports whether err says the caller may not read this.
func unreadable(err error) bool { return grpcstatus.Code(err) == codes.PermissionDenied }

// inheritedRoles lists what the ServiceAccount holds in the Project: its own
// Roles, and what else IAM resolves for it. A part that may not be read is
// named, so that the rest still shows.
func (g grants) inheritedRoles(ctx context.Context, res Resolved, serviceAccountID string) ([]string, error) {
	listed := map[string]bool{}
	lines, err := g.directRoles(ctx, res, serviceAccountID, listed)
	if unreadable(err) {
		lines = []string{"its Roles could not be read"}
	} else if err != nil {
		return nil, err
	}
	more, err := g.elsewhereInProject(ctx, res.ProjectID, serviceAccountID, listed)
	switch {
	case uncheckable(err):
		return append(lines, "what it has from Groups could not be checked"), nil
	case err != nil:
		return nil, err
	case more != "":
		return append(lines, more), nil
	}
	return lines, nil
}

// directRoles is a line for each Role bound to the ServiceAccount itself, and
// adds their keys to listed.
func (g grants) directRoles(ctx context.Context, res Resolved, serviceAccountID string, listed map[string]bool) ([]string, error) {
	bindings, err := g.reader.RoleBindings(ctx, res.ProjectID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, b := range bindings {
		if isServiceAccount(b.GetPrincipal(), serviceAccountID) {
			ids = append(ids, b.GetRoleId())
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	roles, err := g.reader.Roles(ctx, res.ProjectID)
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, id := range ids {
		j := slices.IndexFunc(roles, func(r *iamv1.Role) bool { return r.GetRoleId() == id })
		if j < 0 {
			lines = append(lines, fmt.Sprintf("it holds the Role %s, which could not be read (it needs iam.roles.read)", id))
			continue
		}
		// The release may be written before the manifest's change of the
		// Role, or without it: show what it holds now too.
		keys := slices.Concat(roles[j].GetPermissionKeys(), g.keysOf(res, roles[j]))
		slices.Sort(keys)
		keys = slices.Compact(keys)
		addKeys(listed, keys)
		lines = append(lines, fmt.Sprintf("it holds Role %q: %s", roles[j].GetName(), strings.Join(keys, ", ")))
	}
	slices.Sort(lines)
	return lines, nil
}

// boundAccounts lists the Project's ServiceAccounts that something is bound
// to, with what is bound. It reads the bindings once for the whole Project.
func boundAccounts(ctx context.Context, reader GrantReader, projectID string) ([]boundAccount, error) {
	bindings, err := reader.WorkloadBindings(ctx, projectID, "")
	if err != nil {
		return nil, err
	}
	if len(bindings) == 0 {
		return nil, nil
	}
	accounts, err := reader.ServiceAccounts(ctx, projectID)
	if err != nil {
		return nil, err
	}
	subjects := map[string][]string{}
	for _, b := range bindings {
		subjects[b.GetServiceAccountId()] = append(subjects[b.GetServiceAccountId()], b.GetSubject())
	}
	var out []boundAccount
	for _, account := range accounts {
		id := account.GetServiceAccountId()
		if s, ok := subjects[id]; ok {
			out = append(out, boundAccount{account: account, subjects: s})
			delete(subjects, id)
		}
	}
	// Made since the accounts were listed: named by id rather than dropped,
	// which would read as no access.
	for _, id := range slices.Sorted(maps.Keys(subjects)) {
		out = append(out, boundAccount{account: &iamv1.ServiceAccount{ServiceAccountId: id, Name: id}, subjects: subjects[id]})
	}
	return out, nil
}
