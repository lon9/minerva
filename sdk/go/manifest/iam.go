package manifest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// The rules of ADR-0180: a manifest grants access only to what it declares, and
// never takes over a ServiceAccount or custom Role it does not manage.

// GrantsAccess reports whether resources of this kind decide who may do what.
func (k Kind) GrantsAccess() bool {
	switch k {
	case KindServiceAccount, KindRole, KindRoleBinding, KindWorkloadIdentityBinding:
		return true
	}
	return false
}

// GrantReader is implemented by a Finder that can read what is already granted,
// which the plan of an IAM kind reports.
type GrantReader interface {
	ServiceAccounts(ctx context.Context, projectID string) ([]*iamv1.ServiceAccount, error)
	Roles(ctx context.Context, projectID string) ([]*iamv1.Role, error)
	RoleBindings(ctx context.Context, projectID string) ([]*iamv1.RoleBinding, error)
	WorkloadBindings(ctx context.Context, projectID, serviceAccountID string) ([]*iamv1.WorkloadIdentityBinding, error)
	// ServiceAccountPermissions are the keys IAM resolves for the
	// ServiceAccount in the Project, Groups included, sorted.
	ServiceAccountPermissions(ctx context.Context, projectID, serviceAccountID string) ([]string, error)
	// DelegationRefusal is why IAM would not let the caller bind a workload to
	// the ServiceAccount, or "" when it would.
	DelegationRefusal(ctx context.Context, projectID, serviceAccountID string) (string, error)
}

var errNoGrantReader = errors.New("IAM resources cannot be planned: the finder cannot read grants")

// Roles implements GrantReader.
func (f ClientFinder) Roles(ctx context.Context, projectID string) ([]*iamv1.Role, error) {
	if f.IAM == nil {
		return nil, errNoGrantReader
	}
	return collect(f.IAM.ListRoles(ctx, projectID))
}

// ServiceAccountPermissions implements GrantReader.
func (f ClientFinder) ServiceAccountPermissions(ctx context.Context, projectID, serviceAccountID string) ([]string, error) {
	if f.IAM == nil {
		return nil, errNoGrantReader
	}
	resp, err := f.IAM.ListServiceAccountPermissions(ctx, projectID, serviceAccountID)
	if err != nil {
		return nil, err
	}
	return unionKeys(resp.GetPermissionKeys(), resp.GetServiceDisabledPermissionKeys()), nil
}

// DelegationRefusal implements GrantReader.
func (f ClientFinder) DelegationRefusal(ctx context.Context, projectID, serviceAccountID string) (string, error) {
	if f.IAM == nil {
		return "", errNoGrantReader
	}
	resp, err := f.IAM.ListServiceAccountPermissions(ctx, projectID, serviceAccountID)
	if err != nil {
		return "", err
	}
	return resp.GetDelegationRefusal(), nil
}

// unionKeys joins the usable keys with those of services not enabled, so that
// enabling a service does not change what a plan says.
func unionKeys(usable, serviceDisabled []string) []string {
	keys := slices.Concat(usable, serviceDisabled)
	slices.Sort(keys)
	return slices.Compact(keys)
}

// elsewhereInProject is the line of what the ServiceAccount has beyond the keys
// already listed, which a Group gives: empty when there is nothing more.
func (g grants) elsewhereInProject(ctx context.Context, projectID, serviceAccountID string, listed map[string]bool) (string, error) {
	keys, err := g.reader.ServiceAccountPermissions(ctx, projectID, serviceAccountID)
	if err != nil {
		return "", err
	}
	var more []string
	for _, k := range keys {
		if !listed[k] {
			more = append(more, k)
		}
	}
	if len(more) == 0 {
		return "", nil
	}
	return "it currently also has, besides the keys listed here: " + strings.Join(more, ", "), nil
}

func addKeys(set map[string]bool, keys []string) {
	for _, k := range keys {
		set[k] = true
	}
}

// ServiceAccounts implements GrantReader.
func (f ClientFinder) ServiceAccounts(ctx context.Context, projectID string) ([]*iamv1.ServiceAccount, error) {
	if f.IAM == nil {
		return nil, errNoGrantReader
	}
	return collect(f.IAM.ListServiceAccounts(ctx, projectID))
}

// RoleBindings implements GrantReader.
func (f ClientFinder) RoleBindings(ctx context.Context, projectID string) ([]*iamv1.RoleBinding, error) {
	if f.IAM == nil {
		return nil, errNoGrantReader
	}
	return collect(f.IAM.ListRoleBindings(ctx, projectID))
}

// WorkloadBindings implements GrantReader.
func (f ClientFinder) WorkloadBindings(ctx context.Context, projectID, serviceAccountID string) ([]*iamv1.WorkloadIdentityBinding, error) {
	if f.IAM == nil {
		return nil, errNoGrantReader
	}
	return f.IAM.ListWorkloadIdentityBindings(ctx, projectID, serviceAccountID)
}

// findGrant is Find for the IAM kinds. A binding is identified by what it
// joins, so it is absent while either side is still to be created.
func (f ClientFinder) findGrant(ctx context.Context, res Resolved, refIDs map[string]string) (proto.Message, error) {
	if f.IAM == nil {
		return nil, errNoGrantReader
	}
	switch res.Kind {
	case KindServiceAccount:
		return findIn(f.IAM.ListServiceAccounts(ctx, res.ProjectID), res.Metadata.Name)
	case KindRole:
		return f.role(ctx, res.ProjectID, res.Metadata.Name)
	case KindRoleBinding:
		return f.roleBinding(ctx, res.ProjectID, refIDs["serviceAccount"], refIDs["role"])
	default:
		return f.workloadBinding(ctx, res, refIDs)
	}
}

// role prefers the built-in role of a name, so that a custom role cannot stand
// in for the one a binding means.
func (f ClientFinder) role(ctx context.Context, projectID, name string) (proto.Message, error) {
	roles, err := f.Roles(ctx, projectID)
	if err != nil {
		return nil, err
	}
	var custom *iamv1.Role
	for _, r := range roles {
		if r.GetName() != name {
			continue
		}
		slices.Sort(r.PermissionKeys)
		if r.GetType() != iamv1.RoleType_ROLE_TYPE_CUSTOM {
			return r, nil
		}
		custom = r
	}
	if custom == nil {
		return nil, nil
	}
	return custom, nil
}

func (f ClientFinder) roleBinding(ctx context.Context, projectID, serviceAccountID, roleID string) (proto.Message, error) {
	if serviceAccountID == "" || roleID == "" {
		return nil, nil
	}
	bindings, err := f.RoleBindings(ctx, projectID)
	if err != nil {
		return nil, err
	}
	for _, b := range bindings {
		if isServiceAccount(b.GetPrincipal(), serviceAccountID) && b.GetRoleId() == roleID {
			return b, nil
		}
	}
	return nil, nil
}

func (f ClientFinder) workloadBinding(ctx context.Context, res Resolved, refIDs map[string]string) (proto.Message, error) {
	serviceAccountID, workloadID := refIDs["serviceAccount"], workloadIDOf(refIDs)
	if serviceAccountID == "" || workloadID == "" {
		return nil, nil
	}
	bindings, err := f.WorkloadBindings(ctx, res.ProjectID, serviceAccountID)
	if err != nil {
		return nil, err
	}
	for _, b := range bindings {
		if subjectNames(b.GetSubject(), res.EnvironmentID, workloadID) {
			return b, nil
		}
	}
	return nil, nil
}

// workloadRefs are the refs keys of a WorkloadIdentityBinding's workload.
var workloadRefs = []string{"application", "function", "job"}

func workloadIDOf(refIDs map[string]string) string {
	for _, key := range workloadRefs {
		if id := refIDs[key]; id != "" {
			return id
		}
	}
	return ""
}

// subjectNames reports whether a binding's Kubernetes subject is the workload's:
// system:serviceaccount:env-<environment id>:<workload id>.
func subjectNames(subject, environmentID, workloadID string) bool {
	return strings.HasSuffix(subject, ":env-"+environmentID+":"+workloadID)
}

func isServiceAccount(p *iamv1.Principal, id string) bool {
	return p.GetPrincipalType() == iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT && p.GetPrincipalId() == id
}

// refuseForeign stops at a ServiceAccount or Role that exists and is not this
// manager's. Using it would hand a declared workload whatever it already holds,
// or add to what its present holders have. Adopt does not lift this.
func refuseForeign(res Resolved, live proto.Message, mark Marking) error {
	if live == nil || (res.Kind != KindServiceAccount && res.Kind != KindRole) {
		return nil
	}
	if role, ok := live.(*iamv1.Role); ok && role.GetType() != iamv1.RoleType_ROLE_TYPE_CUSTOM {
		return fmt.Errorf("%s %q: the name is taken by a built-in role", res.Kind, res.Metadata.Name)
	}
	if owner := managerOf(live); mark.Manager == "" || owner != mark.Manager {
		return fmt.Errorf("%s %q already exists and is not managed by %q (it is managed by %q): a manifest only changes the ServiceAccounts and Roles it created, so use another name",
			res.Kind, res.Metadata.Name, mark.Manager, owner)
	}
	return nil
}

// refuseUndeclared keeps a binding within its manifest: its ServiceAccount and
// workload are declared there, and its Role is declared there or built in.
func refuseUndeclared(ctx context.Context, f Finder, res Resolved, target Kind, name string, planned map[string]Entry) error {
	if !res.Kind.GrantsAccess() {
		return nil
	}
	probe := refProbe(res, target, name)
	if _, declared := planned[nodeKey(target, res.Metadata.Project, probe.Metadata.Environment, name)]; declared {
		return nil
	}
	if target != KindRole {
		return fmt.Errorf("%s %q: %s %q must be declared in the same manifest", res.Kind, res.Metadata.Name, target, name)
	}
	live, err := f.Find(ctx, probe, nil)
	if err != nil {
		return err
	}
	if role, ok := live.(*iamv1.Role); ok && role.GetType() == iamv1.RoleType_ROLE_TYPE_CUSTOM {
		return fmt.Errorf("%s %q: Role %q is a custom role the manifest does not declare; declare it, or use a built-in role", res.Kind, res.Metadata.Name, name)
	}
	return nil
}

// refuseRepeatedGrants stops two bindings that would be the same one, or that
// would bind one workload twice.
func refuseRepeatedGrants(rs []Resolved) error {
	seen := map[string]string{}
	for _, r := range rs {
		var key string
		switch r.Kind {
		case KindRoleBinding:
			key = strings.Join([]string{string(r.Kind), r.ProjectID, r.Refs["serviceAccount"], r.Refs["role"]}, "\x00")
		case KindWorkloadIdentityBinding:
			parts := []string{string(r.Kind), r.ProjectID, r.Metadata.Environment}
			for _, ref := range workloadRefs {
				parts = append(parts, r.Refs[ref])
			}
			key = strings.Join(parts, "\x00")
		default:
			continue
		}
		if first, dup := seen[key]; dup {
			return fmt.Errorf("%s %q grants the same as %q", r.Kind, r.Metadata.Name, first)
		}
		seen[key] = r.Metadata.Name
	}
	return nil
}

// grants is what describeGrants reads once per plan.
type grants struct {
	f       Finder
	reader  GrantReader
	planned map[string]Entry
}

// describeGrants records on each IAM entry what applying it lets someone do, and
// what the ServiceAccounts and Roles it reuses already give.
func describeGrants(ctx context.Context, f Finder, p *Plan, planned map[string]Entry) error {
	if !slices.ContainsFunc(p.Entries, func(e Entry) bool { return e.Resolved.Kind.GrantsAccess() }) {
		return nil
	}
	reader, ok := f.(GrantReader)
	if !ok {
		return errNoGrantReader
	}
	g := grants{f: f, reader: reader, planned: planned}
	for i := range p.Entries {
		e := &p.Entries[i]
		lines, err := g.describe(ctx, *e, p.Entries)
		if err != nil {
			return fmt.Errorf("%s %q: %w", e.Resolved.Kind, e.Resolved.Metadata.Name, err)
		}
		e.Grants = lines
		e.Warnings = append(e.Warnings, lines...)
		// Not part of Grants: whether apply succeeds depends on who applies, and
		// the plan hash must not.
		w, err := g.bindingRefusal(ctx, *e, p.Entries)
		if err != nil {
			return fmt.Errorf("%s %q: %w", e.Resolved.Kind, e.Resolved.Metadata.Name, err)
		}
		if w != "" {
			e.Warnings = append(e.Warnings, w)
		}
	}
	return nil
}

func (g grants) describe(ctx context.Context, e Entry, all []Entry) ([]string, error) {
	res, action := e.Resolved, e.Change.Action
	switch res.Kind {
	case KindRoleBinding:
		if action != ActionCreate {
			return nil, nil
		}
		keys, err := g.roleKeys(ctx, res)
		if err != nil {
			return nil, err
		}
		return []string{fmt.Sprintf("gives ServiceAccount %q the Role %q: %s", res.Refs["serviceAccount"], res.Refs["role"], strings.Join(keys, ", "))}, nil
	case KindWorkloadIdentityBinding:
		return g.workloadGrant(ctx, e, all)
	case KindRole:
		return g.roleChange(ctx, e, all)
	case KindServiceAccount:
		return g.alreadyHeld(ctx, e, all)
	}
	return nil, nil
}

// workloadGrant lists everything a workload gets by being bound: every Role its
// ServiceAccount will hold, whether or not this apply creates that binding.
func (g grants) workloadGrant(ctx context.Context, e Entry, all []Entry) ([]string, error) {
	res := e.Resolved
	var kind Kind
	var workload string
	for _, ref := range workloadRefs {
		if name := res.Refs[ref]; name != "" {
			kind, workload = kinds[res.Kind].refs[ref], name
		}
	}
	// A replaced workload has a new id, so it is bound anew.
	replaced := g.planned[nodeKey(kind, res.Metadata.Project, res.Metadata.Environment, workload)].Change.Action == ActionReplace
	if e.Change.Action != ActionCreate && !replaced {
		return nil, nil
	}
	name := res.Refs["serviceAccount"]
	lines := []string{fmt.Sprintf("lets %s %q act as ServiceAccount %q, with every Role it holds", kind, workload, name)}
	declared, listed := map[string]bool{}, map[string]bool{}
	var sa *iamv1.ServiceAccount
	for _, other := range all {
		o := other.Resolved
		switch {
		case o.ProjectID != res.ProjectID:
		case o.Kind == KindServiceAccount && o.Metadata.Name == name:
			sa, _ = other.Live.(*iamv1.ServiceAccount)
		case o.Kind == KindRoleBinding && o.Refs["serviceAccount"] == name:
			keys, err := g.roleKeys(ctx, o)
			if err != nil {
				return nil, err
			}
			addKeys(listed, keys)
			lines = append(lines, fmt.Sprintf("it holds Role %q: %s", o.Refs["role"], strings.Join(keys, ", ")))
			if binding, ok := other.Live.(*iamv1.RoleBinding); ok {
				declared[binding.GetRoleId()] = true
			}
		}
	}
	if sa == nil {
		return lines, nil
	}
	held, err := g.heldRoles(ctx, res.ProjectID, sa.GetServiceAccountId(), declared)
	if err != nil {
		return nil, err
	}
	for _, role := range held {
		keys := g.keysOf(res, role)
		addKeys(listed, keys)
		lines = append(lines, fmt.Sprintf("it also holds Role %q: %s", role.GetName(), strings.Join(keys, ", ")))
	}
	more, err := g.elsewhereInProject(ctx, res.ProjectID, sa.GetServiceAccountId(), listed)
	if err != nil {
		return nil, err
	}
	if more != "" {
		lines = append(lines, more)
	}
	return append(lines, fmt.Sprintf("ServiceAccount %q already exists: what other Projects give it is not shown", name)), nil
}

// bindingRefusal is the warning for a binding the plan creates that the caller
// may not make, or "" when there is none. A ServiceAccount the plan creates is
// checked by IAM when its Roles are bound.
func (g grants) bindingRefusal(ctx context.Context, e Entry, all []Entry) (string, error) {
	if e.Resolved.Kind != KindWorkloadIdentityBinding || len(e.Grants) == 0 {
		return "", nil
	}
	for _, other := range all {
		o := other.Resolved
		if o.ProjectID != e.Resolved.ProjectID || o.Kind != KindServiceAccount || o.Metadata.Name != e.Resolved.Refs["serviceAccount"] {
			continue
		}
		sa, ok := other.Live.(*iamv1.ServiceAccount)
		if !ok {
			return "", nil
		}
		refusal, err := g.reader.DelegationRefusal(ctx, o.ProjectID, sa.GetServiceAccountId())
		if err != nil || refusal == "" {
			return "", err
		}
		return "apply will fail at this binding: " + refusal, nil
	}
	return "", nil
}

// keysOf are the permissions role holds once this plan is applied: a custom Role
// the manifest declares takes its declared keys.
func (g grants) keysOf(res Resolved, role *iamv1.Role) []string {
	if e, ok := g.planned[nodeKey(KindRole, res.Metadata.Project, "", role.GetName())]; ok && role.GetType() == iamv1.RoleType_ROLE_TYPE_CUSTOM {
		return e.Resolved.Spec.(*iamv1.CreateCustomRoleRequest).GetPermissionKeys()
	}
	return slices.Sorted(slices.Values(role.GetPermissionKeys()))
}

// heldRoles are the Roles bound to the ServiceAccount in the Project, other
// than those in declared, by name. A Role that cannot be read fails the plan:
// it could not say what the Role gives.
func (g grants) heldRoles(ctx context.Context, projectID, serviceAccountID string, declared map[string]bool) ([]*iamv1.Role, error) {
	bindings, err := g.reader.RoleBindings(ctx, projectID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, b := range bindings {
		if isServiceAccount(b.GetPrincipal(), serviceAccountID) && !declared[b.GetRoleId()] {
			ids = append(ids, b.GetRoleId())
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	roles, err := g.reader.Roles(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out := make([]*iamv1.Role, len(ids))
	for i, id := range ids {
		j := slices.IndexFunc(roles, func(r *iamv1.Role) bool { return r.GetRoleId() == id })
		if j < 0 {
			return nil, fmt.Errorf("a ServiceAccount holds the Role %s, which cannot be read (it needs iam.roles.read)", id)
		}
		out[i] = roles[j]
	}
	slices.SortFunc(out, func(a, b *iamv1.Role) int { return strings.Compare(a.GetName(), b.GetName()) })
	return out, nil
}

// GrantLines are the access p gives, one line per grant.
func (p Plan) GrantLines() []string {
	var lines []string
	for _, e := range p.Entries {
		subject := fmt.Sprintf("%s %q", e.Resolved.Kind, e.Resolved.Metadata.Name)
		if env := e.Resolved.Metadata.Environment; env != "" {
			subject += fmt.Sprintf(" in Environment %q", env)
		}
		for _, g := range e.Grants {
			lines = append(lines, subject+": "+g)
		}
	}
	return lines
}

// SameGrants is an ApplyOptions.ConfirmPlan that refuses a plan giving other
// access than shown, the one a person confirmed.
func SameGrants(shown Plan) func(Plan) error {
	return func(now Plan) error {
		if !slices.Equal(shown.GrantLines(), now.GrantLines()) {
			return errors.New("the access this manifest gives changed since the plan was shown; nothing was written, so plan and apply again")
		}
		return nil
	}
}

// roleKeys are the permissions of a binding's Role: the declared ones, else
// those of the built-in role.
func (g grants) roleKeys(ctx context.Context, binding Resolved) ([]string, error) {
	name := binding.Refs["role"]
	if e, ok := g.planned[nodeKey(KindRole, binding.Metadata.Project, "", name)]; ok {
		return e.Resolved.Spec.(*iamv1.CreateCustomRoleRequest).GetPermissionKeys(), nil
	}
	live, err := g.f.Find(ctx, refProbe(binding, KindRole, name), nil)
	if err != nil {
		return nil, err
	}
	role, ok := live.(*iamv1.Role)
	if !ok {
		return nil, fmt.Errorf("role %q does not exist", name)
	}
	return slices.Sorted(slices.Values(role.GetPermissionKeys())), nil
}

// roleChange names the holders outside the manifest of a Role it is about to
// change: they get the new keys too.
func (g grants) roleChange(ctx context.Context, e Entry, all []Entry) ([]string, error) {
	keys := strings.Join(e.Resolved.Spec.(*iamv1.CreateCustomRoleRequest).GetPermissionKeys(), ", ")
	switch e.Change.Action {
	case ActionCreate:
		return []string{"holds: " + keys}, nil
	case ActionUpdate:
	default:
		return nil, nil
	}
	lines := []string{"changes what every holder of this Role may do, to: " + keys}
	role, ok := e.Live.(*iamv1.Role)
	if !ok {
		return lines, nil
	}
	declared := map[string]bool{}
	for _, other := range all {
		if sa, ok := other.Live.(*iamv1.ServiceAccount); ok {
			declared[sa.GetServiceAccountId()] = true
		}
	}
	bindings, err := g.reader.RoleBindings(ctx, e.Resolved.ProjectID)
	if err != nil {
		return nil, err
	}
	var others []string
	for _, b := range bindings {
		p := b.GetPrincipal()
		if b.GetRoleId() != role.GetRoleId() || (declared[p.GetPrincipalId()] && isServiceAccount(p, p.GetPrincipalId())) {
			continue
		}
		others = append(others, strings.ToLower(strings.TrimPrefix(p.GetPrincipalType().String(), "PRINCIPAL_TYPE_"))+" "+p.GetPrincipalId())
	}
	if len(others) > 0 {
		slices.Sort(others)
		lines = append(lines, "is also held, outside this manifest, by: "+strings.Join(others, ", "))
	}
	return lines, nil
}

// alreadyHeld reports the Roles and workloads an existing ServiceAccount has
// that this manifest does not give it.
func (g grants) alreadyHeld(ctx context.Context, e Entry, all []Entry) ([]string, error) {
	sa, ok := e.Live.(*iamv1.ServiceAccount)
	if !ok {
		return nil, nil
	}
	res := e.Resolved
	declaredRoles, declaredWorkloads, listed := map[string]bool{}, []string{}, map[string]bool{}
	for _, other := range all {
		o := other.Resolved
		if o.Refs["serviceAccount"] != res.Metadata.Name || o.ProjectID != res.ProjectID {
			continue
		}
		if o.Kind == KindRoleBinding {
			keys, err := g.roleKeys(ctx, o)
			if err != nil {
				return nil, err
			}
			addKeys(listed, keys)
		}
		if other.Live == nil {
			continue
		}
		switch live := other.Live.(type) {
		case *iamv1.RoleBinding:
			declaredRoles[live.GetRoleId()] = true
		case *iamv1.WorkloadIdentityBinding:
			declaredWorkloads = append(declaredWorkloads, live.GetSubject())
		}
	}
	held, err := g.heldRoles(ctx, res.ProjectID, sa.GetServiceAccountId(), declaredRoles)
	if err != nil {
		return nil, err
	}
	var lines []string
	if len(held) > 0 {
		names := make([]string, len(held))
		for i, role := range held {
			names[i] = role.GetName()
			addKeys(listed, g.keysOf(res, role))
		}
		lines = append(lines, "already holds Roles this manifest does not give it: "+strings.Join(names, ", "))
	}
	more, err := g.elsewhereInProject(ctx, res.ProjectID, sa.GetServiceAccountId(), listed)
	if err != nil {
		return nil, err
	}
	if more != "" {
		lines = append(lines, more)
	}
	workloads, err := g.reader.WorkloadBindings(ctx, res.ProjectID, sa.GetServiceAccountId())
	if err != nil {
		return nil, err
	}
	var subjects []string
	for _, w := range workloads {
		if !slices.Contains(declaredWorkloads, w.GetSubject()) {
			subjects = append(subjects, w.GetSubject())
		}
	}
	if len(subjects) > 0 {
		slices.Sort(subjects)
		lines = append(lines, "is already used by workloads this manifest does not bind: "+strings.Join(subjects, ", "))
	}
	return lines, nil
}
