package manifest

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

const iamManifest = `apiVersion: minerva.dev/v1
kind: Application
metadata: {name: web, environment: prod}
---
apiVersion: minerva.dev/v1
kind: WorkloadIdentityBinding
metadata: {name: web-identity, environment: prod}
refs: {serviceAccount: app, application: web}
---
apiVersion: minerva.dev/v1
kind: RoleBinding
metadata: {name: app-tasks}
refs: {serviceAccount: app, role: tasks}
---
apiVersion: minerva.dev/v1
kind: ServiceAccount
metadata: {name: app}
---
apiVersion: minerva.dev/v1
kind: Role
metadata: {name: tasks}
spec: {permissionKeys: [project.tasks.delete, project.tasks.create]}
`

var consoleMark = Marking{Manager: "console"}

func managed() map[string]string { return map[string]string{ManagedByLabel: "console"} }

// iamFinder is a fakeFinder that also reads grants.
type iamFinder struct {
	fakeFinder
	bindings  []*iamv1.RoleBinding
	workloads []*iamv1.WorkloadIdentityBinding
	roles     []*iamv1.Role
	effective map[string][]string // permission keys by ServiceAccount id
	refusal   string
}

func (f *iamFinder) DelegationRefusal(context.Context, string, string) (string, error) {
	return f.refusal, nil
}

func (f *iamFinder) ServiceAccountPermissions(_ context.Context, _, serviceAccountID string) ([]string, error) {
	return f.effective[serviceAccountID], nil
}

func (f *iamFinder) ServiceAccounts(context.Context, string) ([]*iamv1.ServiceAccount, error) {
	return nil, nil
}

func (f *iamFinder) Roles(context.Context, string) ([]*iamv1.Role, error) { return f.roles, nil }

func (f *iamFinder) RoleBindings(context.Context, string) ([]*iamv1.RoleBinding, error) {
	return f.bindings, nil
}

func (f *iamFinder) WorkloadBindings(context.Context, string, string) ([]*iamv1.WorkloadIdentityBinding, error) {
	return f.workloads, nil
}

func iamResources(t *testing.T, manifest string) []Resolved {
	t.Helper()
	parsed, err := Parse(strings.NewReader(manifest))
	require.NoError(t, err)
	ordered, err := Order(parsed)
	require.NoError(t, err)
	out := make([]Resolved, len(ordered))
	for i, r := range ordered {
		out[i] = Resolved{Resource: r, ProjectID: "p1"}
		if !kinds[r.Kind].projectScoped {
			out[i].EnvironmentID = "e1"
		}
	}
	return out
}

func entry(t *testing.T, p Plan, kind Kind) Entry {
	t.Helper()
	for _, e := range p.Entries {
		if e.Resolved.Kind == kind {
			return e
		}
	}
	t.Fatalf("no %s in the plan", kind)
	return Entry{}
}

func warningsOf(e Entry) string { return strings.Join(e.Warnings, "\n") }

func entryResource(t *testing.T, rs []Resolved, kind Kind) Resolved {
	t.Helper()
	for _, r := range rs {
		if r.Kind == kind {
			return r
		}
	}
	t.Fatalf("no %s", kind)
	return Resolved{}
}

func TestOrderPutsGrantsAfterWhatTheyName(t *testing.T) {
	var names []string
	for _, r := range iamResources(t, iamManifest) {
		names = append(names, string(r.Kind))
	}

	assert.Equal(t, []string{"Application", "ServiceAccount", "Role", "RoleBinding", "WorkloadIdentityBinding"}, names)
}

func TestParseSortsPermissionKeys(t *testing.T) {
	rs := iamResources(t, iamManifest)

	role := entryResource(t, rs, KindRole).Spec.(*iamv1.CreateCustomRoleRequest)

	assert.Equal(t, []string{"project.tasks.create", "project.tasks.delete"}, role.GetPermissionKeys())
}

func TestParseRefusesWhatAGrantMayNotWrite(t *testing.T) {
	for name, doc := range map[string]string{
		"a principal":             "kind: RoleBinding\nmetadata: {name: b}\nrefs: {serviceAccount: a, role: r}\nspec: {principal: {principalType: PRINCIPAL_TYPE_USER, principalId: u1}}",
		"a role id":               "kind: RoleBinding\nmetadata: {name: b}\nrefs: {serviceAccount: a, role: r}\nspec: {roleId: r1}",
		"static credentials":      "kind: ServiceAccount\nmetadata: {name: a}\nspec: {skipClientCredentials: false}",
		"a manager label":         "kind: ServiceAccount\nmetadata: {name: a}\nspec: {labels: {paas.dev/managed-by: console}}",
		"two workloads":           "kind: WorkloadIdentityBinding\nmetadata: {name: w, environment: prod}\nrefs: {serviceAccount: a, application: x, job: y}",
		"a binding without a SA":  "kind: RoleBinding\nmetadata: {name: b}\nrefs: {role: r}",
		"a binding of a user ref": "kind: RoleBinding\nmetadata: {name: b}\nrefs: {user: a, role: r}",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(strings.NewReader("apiVersion: minerva.dev/v1\n" + doc))

			assert.Error(t, err)
		})
	}
}

func TestBuildPlanRefusesAGrantToWhatTheManifestDoesNotDeclare(t *testing.T) {
	sa := "apiVersion: minerva.dev/v1\nkind: ServiceAccount\nmetadata: {name: app}\n---\n"
	f := &iamFinder{fakeFinder: fakeFinder{live: map[string]proto.Message{
		"ServiceAccount/other": &iamv1.ServiceAccount{ServiceAccountId: "s9", Name: "other", Labels: managed()},
		"Application/web":      &applicationv1.Application{ApplicationId: "a1", Name: "web"},
		"Role/viewer":          &iamv1.Role{RoleId: "r0", Name: "viewer", Type: iamv1.RoleType_ROLE_TYPE_PREDEFINED},
		"Role/hand":            &iamv1.Role{RoleId: "r9", Name: "hand", Type: iamv1.RoleType_ROLE_TYPE_CUSTOM},
	}}}
	for name, doc := range map[string]string{
		"an existing ServiceAccount": "apiVersion: minerva.dev/v1\nkind: RoleBinding\nmetadata: {name: b}\nrefs: {serviceAccount: other, role: viewer}",
		"an existing workload":       sa + "apiVersion: minerva.dev/v1\nkind: WorkloadIdentityBinding\nmetadata: {name: w, environment: prod}\nrefs: {serviceAccount: app, application: web}",
		"an existing custom Role":    sa + "apiVersion: minerva.dev/v1\nkind: RoleBinding\nmetadata: {name: b}\nrefs: {serviceAccount: app, role: hand}",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := BuildPlan(context.Background(), f, iamResources(t, doc), consoleMark)

			assert.ErrorContains(t, err, "manifest")
		})
	}
}

func TestBuildPlanRefusesAServiceAccountOrRoleItDoesNotManage(t *testing.T) {
	sa := "apiVersion: minerva.dev/v1\nkind: ServiceAccount\nmetadata: {name: app}"
	role := "apiVersion: minerva.dev/v1\nkind: Role\nmetadata: {name: tasks}\nspec: {permissionKeys: [a.b.c]}"
	other := map[string]string{ManagedByLabel: "template-x"}
	for name, tc := range map[string]struct {
		doc  string
		key  string
		live proto.Message
		mark Marking
	}{
		"a ServiceAccount made by hand":   {sa, "ServiceAccount/app", &iamv1.ServiceAccount{ServiceAccountId: "s1", Name: "app"}, consoleMark},
		"another manager's":               {sa, "ServiceAccount/app", &iamv1.ServiceAccount{ServiceAccountId: "s1", Name: "app", Labels: other}, consoleMark},
		"even with adopt":                 {sa, "ServiceAccount/app", &iamv1.ServiceAccount{ServiceAccountId: "s1", Name: "app"}, Marking{Manager: "console", Adopt: true}},
		"without a manager to compare":    {sa, "ServiceAccount/app", &iamv1.ServiceAccount{ServiceAccountId: "s1", Name: "app", Labels: managed()}, Marking{}},
		"a custom Role made by hand":      {role, "Role/tasks", &iamv1.Role{RoleId: "r1", Name: "tasks", Type: iamv1.RoleType_ROLE_TYPE_CUSTOM}, consoleMark},
		"a Role that has a built-in name": {role, "Role/tasks", &iamv1.Role{RoleId: "r1", Name: "tasks", Type: iamv1.RoleType_ROLE_TYPE_PREDEFINED}, consoleMark},
	} {
		t.Run(name, func(t *testing.T) {
			f := &iamFinder{fakeFinder: fakeFinder{live: map[string]proto.Message{tc.key: tc.live}}}

			_, err := BuildPlan(context.Background(), f, iamResources(t, tc.doc), tc.mark)

			assert.Error(t, err)
		})
	}
}

func TestBuildPlanRefusesTheSameGrantTwice(t *testing.T) {
	doc := iamManifest + "---\napiVersion: minerva.dev/v1\nkind: RoleBinding\nmetadata: {name: again}\nrefs: {serviceAccount: app, role: tasks}\n"

	_, err := BuildPlan(context.Background(), &iamFinder{}, iamResources(t, doc), consoleMark)

	assert.ErrorContains(t, err, "app-tasks")
}

func TestBuildPlanShowsWhatIsGranted(t *testing.T) {
	plan, err := BuildPlan(context.Background(), &iamFinder{}, iamResources(t, iamManifest), consoleMark)

	require.NoError(t, err)
	binding := warningsOf(entry(t, plan, KindRoleBinding))
	assert.Contains(t, binding, `ServiceAccount "app"`)
	assert.Contains(t, binding, "project.tasks.create, project.tasks.delete")
	assert.Contains(t, warningsOf(entry(t, plan, KindWorkloadIdentityBinding)), `Application "web"`)
}

func TestBuildPlanShowsWhatAnExistingServiceAccountAndRoleAlreadyHave(t *testing.T) {
	f := &iamFinder{
		fakeFinder: fakeFinder{live: map[string]proto.Message{
			"ServiceAccount/app": &iamv1.ServiceAccount{ServiceAccountId: "s1", Name: "app", Labels: managed()},
			"Role/tasks": &iamv1.Role{RoleId: "r1", Name: "tasks", Type: iamv1.RoleType_ROLE_TYPE_CUSTOM, Labels: managed(),
				PermissionKeys: []string{"project.tasks.create"}, Etag: "e"},
		}},
		bindings: []*iamv1.RoleBinding{
			{RoleBindingId: "b1", RoleId: "r-extra", Principal: &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT, PrincipalId: "s1"}},
			{RoleBindingId: "b2", RoleId: "r1", Principal: &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "u1"}},
		},
		workloads: []*iamv1.WorkloadIdentityBinding{{ServiceAccountId: "s1", Subject: "system:serviceaccount:env-e9:other"}},
		roles:     []*iamv1.Role{{RoleId: "r-extra", Name: "r-extra"}},
	}

	plan, err := BuildPlan(context.Background(), f, iamResources(t, iamManifest), consoleMark)

	require.NoError(t, err)
	sa := warningsOf(entry(t, plan, KindServiceAccount))
	assert.Contains(t, sa, "r-extra")
	assert.Contains(t, sa, "system:serviceaccount:env-e9:other")
	assert.Equal(t, ActionUpdate, entry(t, plan, KindRole).Change.Action)
	assert.Contains(t, warningsOf(entry(t, plan, KindRole)), "user u1")
}

func TestPlanHashCoversTheGrants(t *testing.T) {
	f := &iamFinder{fakeFinder: fakeFinder{live: map[string]proto.Message{
		"Role/viewer": &iamv1.Role{RoleId: "r0", Name: "viewer", Type: iamv1.RoleType_ROLE_TYPE_PREDEFINED, PermissionKeys: []string{"a.b.get"}},
	}}}
	doc := "apiVersion: minerva.dev/v1\nkind: ServiceAccount\nmetadata: {name: app}\n---\napiVersion: minerva.dev/v1\nkind: RoleBinding\nmetadata: {name: b}\nrefs: {serviceAccount: app, role: viewer}"
	hash := func() string {
		plan, err := BuildPlan(context.Background(), f, iamResources(t, doc), consoleMark)
		require.NoError(t, err)
		h, err := PlanHash(plan)
		require.NoError(t, err)
		return h
	}
	before := hash()

	f.live["Role/viewer"] = &iamv1.Role{RoleId: "r0", Name: "viewer", Type: iamv1.RoleType_ROLE_TYPE_PREDEFINED, PermissionKeys: []string{"a.b.delete", "a.b.get"}}

	assert.NotEqual(t, before, hash())
}

func TestCreateRequestForGrants(t *testing.T) {
	rs := iamResources(t, iamManifest)

	sa, err := CreateRequest(consoleMark.Apply(entryResource(t, rs, KindServiceAccount), nil), nil)
	require.NoError(t, err)
	got := sa.(*iamv1.CreateServiceAccountRequest)
	assert.True(t, got.GetSkipClientCredentials(), "a declared ServiceAccount never gets a client secret")
	assert.Equal(t, "app", got.GetName())
	assert.Equal(t, "p1", got.GetProjectId())
	assert.Equal(t, managed(), got.GetLabels())

	binding, err := CreateRequest(entryResource(t, rs, KindRoleBinding), map[string]string{"serviceAccount": "s1", "role": "r1"})
	require.NoError(t, err)
	rb := binding.(*iamv1.CreateRoleBindingRequest)
	assert.Equal(t, iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT, rb.GetPrincipal().GetPrincipalType())
	assert.Equal(t, "s1", rb.GetPrincipal().GetPrincipalId())
	assert.Equal(t, "r1", rb.GetRoleId())

	workload, err := CreateRequest(entryResource(t, rs, KindWorkloadIdentityBinding), map[string]string{"serviceAccount": "s1", "application": "a1"})
	require.NoError(t, err)
	wib := workload.(*iamv1.CreateWorkloadIdentityBindingRequest)
	assert.Equal(t, []string{"p1", "e1", "s1", "a1"}, []string{wib.GetProjectId(), wib.GetEnvironmentId(), wib.GetServiceAccountId(), wib.GetApplicationId()})
}

func TestGrantsNeedNoEnabledService(t *testing.T) {
	rs := iamResources(t, iamManifest)

	assert.Equal(t, []string{"application"}, ServicesFor(rs))
}

// A new workload gets whatever its ServiceAccount holds, so its binding lists
// all of it, whether or not the RoleBinding is new.
func TestBuildPlanShowsEverythingANewWorkloadGets(t *testing.T) {
	sa := &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT, PrincipalId: "s1"}
	f := &iamFinder{
		fakeFinder: fakeFinder{live: map[string]proto.Message{
			"ServiceAccount/app": &iamv1.ServiceAccount{ServiceAccountId: "s1", Name: "app", Labels: managed()},
			"Role/viewer":        &iamv1.Role{RoleId: "r0", Name: "viewer", Type: iamv1.RoleType_ROLE_TYPE_PREDEFINED, PermissionKeys: []string{"a.b.get"}},
			"RoleBinding/b":      &iamv1.RoleBinding{RoleBindingId: "b1", RoleId: "r0", Principal: sa},
		}},
		bindings: []*iamv1.RoleBinding{{RoleBindingId: "b1", RoleId: "r0", Principal: sa}, {RoleBindingId: "b2", RoleId: "rx", Principal: sa}},
		roles:    []*iamv1.Role{{RoleId: "rx", Name: "admin", PermissionKeys: []string{"a.b.delete"}}},
	}
	doc := `apiVersion: minerva.dev/v1
kind: ServiceAccount
metadata: {name: app}
---
apiVersion: minerva.dev/v1
kind: RoleBinding
metadata: {name: b}
refs: {serviceAccount: app, role: viewer}
---
apiVersion: minerva.dev/v1
kind: Application
metadata: {name: web, environment: prod}
---
apiVersion: minerva.dev/v1
kind: WorkloadIdentityBinding
metadata: {name: w, environment: prod}
refs: {serviceAccount: app, application: web}
`

	plan, err := BuildPlan(context.Background(), f, iamResources(t, doc), consoleMark)

	require.NoError(t, err)
	got := warningsOf(entry(t, plan, KindWorkloadIdentityBinding))
	assert.Contains(t, got, `Role "viewer": a.b.get`)
	assert.Contains(t, got, `Role "admin": a.b.delete`)
	assert.Contains(t, got, "other Projects")
}

func TestParseRefusesARoleWithoutKeysAndControlCharacters(t *testing.T) {
	for name, doc := range map[string]string{
		"no spec":             "kind: Role\nmetadata: {name: r}",
		"an empty list":       "kind: Role\nmetadata: {name: r}\nspec: {permissionKeys: []}",
		"an escape in a name": "kind: Role\nmetadata: {name: \"r\\x1b[8m\"}\nspec: {permissionKeys: [a.b.c]}",
		"an escape in a key":  "kind: Role\nmetadata: {name: r}\nspec: {permissionKeys: [\"a\\x1b[8m\"]}",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(strings.NewReader("apiVersion: minerva.dev/v1\n" + doc))

			assert.Error(t, err)
		})
	}
}

func TestSameGrantsRefusesAPlanThatGivesSomethingElse(t *testing.T) {
	f := &iamFinder{fakeFinder: fakeFinder{live: map[string]proto.Message{
		"Role/viewer": &iamv1.Role{RoleId: "r0", Name: "viewer", Type: iamv1.RoleType_ROLE_TYPE_PREDEFINED, PermissionKeys: []string{"a.b.get"}},
	}}}
	doc := "apiVersion: minerva.dev/v1\nkind: ServiceAccount\nmetadata: {name: app}\n---\napiVersion: minerva.dev/v1\nkind: RoleBinding\nmetadata: {name: b}\nrefs: {serviceAccount: app, role: viewer}"
	build := func() Plan {
		plan, err := BuildPlan(context.Background(), f, iamResources(t, doc), consoleMark)
		require.NoError(t, err)
		return plan
	}
	check := SameGrants(build())
	assert.NoError(t, check(build()))

	f.live["Role/viewer"] = &iamv1.Role{RoleId: "r0", Name: "viewer", Type: iamv1.RoleType_ROLE_TYPE_PREDEFINED, PermissionKeys: []string{"a.b.delete"}}

	assert.Error(t, check(build()))
}

// A run that stops halfway must not leave a workload bound to a ServiceAccount
// whose Roles were not yet brought to what the plan showed, whatever order the
// documents are written in.
func TestOrderBindsAWorkloadAfterTheRolesOfItsServiceAccount(t *testing.T) {
	doc := `apiVersion: minerva.dev/v1
kind: ServiceAccount
metadata: {name: app}
---
apiVersion: minerva.dev/v1
kind: Application
metadata: {name: web, environment: prod}
---
apiVersion: minerva.dev/v1
kind: WorkloadIdentityBinding
metadata: {name: w, environment: prod}
refs: {serviceAccount: app, application: web}
---
apiVersion: minerva.dev/v1
kind: Role
metadata: {name: tasks}
spec: {permissionKeys: [a.b.c]}
---
apiVersion: minerva.dev/v1
kind: Role
metadata: {name: unbound}
spec: {permissionKeys: [a.b.c]}
---
apiVersion: minerva.dev/v1
kind: RoleBinding
metadata: {name: b}
refs: {serviceAccount: app, role: tasks}
`

	rs := iamResources(t, doc)

	assert.Equal(t, KindWorkloadIdentityBinding, rs[len(rs)-1].Kind)
}

// What a manifest carries is printed for a person to approve: a control
// character in any of it must not reach the terminal and rewrite the plan.
func TestWriteTableEscapesControlCharacters(t *testing.T) {
	plan := Plan{
		Entries: []Entry{{
			Resolved: Resolved{Resource: Resource{Kind: KindApplication, Metadata: Metadata{Name: "web"}}},
			Change:   Change{Action: ActionNone},
			Release:  &ReleaseChange{To: "\x1b[8m@sha256:aa"},
			Warnings: []string{"copies \x1b[9A\x1b[J into the environment"},
		}},
		Notes: []string{"a\rb"},
	}
	var out bytes.Buffer

	require.NoError(t, plan.WriteTable(&out))

	assert.NotContains(t, out.String(), "\x1b")
	assert.NotContains(t, out.String(), "\r")
	assert.Contains(t, out.String(), `\x1b[8m@sha256:aa`)
}

const reusedAccount = `apiVersion: minerva.dev/v1
kind: ServiceAccount
metadata: {name: app}
---
apiVersion: minerva.dev/v1
kind: RoleBinding
metadata: {name: b}
refs: {serviceAccount: app, role: viewer}
---
apiVersion: minerva.dev/v1
kind: Application
metadata: {name: web, environment: prod}
---
apiVersion: minerva.dev/v1
kind: WorkloadIdentityBinding
metadata: {name: w, environment: prod}
refs: {serviceAccount: app, application: web}
`

// A Group's Roles reach the ServiceAccount without a RoleBinding naming it, so
// only what IAM resolves shows them.
func TestBuildPlanShowsWhatAReusedServiceAccountHasThroughGroups(t *testing.T) {
	f := &iamFinder{
		fakeFinder: fakeFinder{live: map[string]proto.Message{
			"ServiceAccount/app": &iamv1.ServiceAccount{ServiceAccountId: "s1", Name: "app", Labels: managed()},
			"Role/viewer":        &iamv1.Role{RoleId: "r0", Name: "viewer", Type: iamv1.RoleType_ROLE_TYPE_PREDEFINED, PermissionKeys: []string{"a.b.get"}},
		}},
		effective: map[string][]string{"s1": {"a.b.delete", "a.b.get"}},
	}

	plan, err := BuildPlan(context.Background(), f, iamResources(t, reusedAccount), consoleMark)

	require.NoError(t, err)
	for _, kind := range []Kind{KindServiceAccount, KindWorkloadIdentityBinding} {
		got := warningsOf(entry(t, plan, kind))
		assert.Contains(t, got, "besides the keys listed here: a.b.delete", kind)
		assert.NotContains(t, got, "besides the keys listed here: a.b.delete, a.b.get", "a declared Role's keys are not repeated")
	}
	wider := *f
	wider.effective = map[string][]string{"s1": {"a.b.create", "a.b.delete", "a.b.get"}}
	now, err := BuildPlan(context.Background(), &wider, iamResources(t, reusedAccount), consoleMark)
	require.NoError(t, err)
	assert.Error(t, SameGrants(plan)(now), "a Group that gained a Role changes what was confirmed")
}

// Enabling a service moves keys from one list to the other, and must not change
// what was confirmed.
func TestUnionKeysIgnoresWhetherAServiceIsEnabled(t *testing.T) {
	before := unionKeys([]string{"a.b.get"}, []string{"kv.stores.create", "a.b.get"})
	after := unionKeys([]string{"kv.stores.create", "a.b.get"}, nil)

	assert.Equal(t, []string{"a.b.get", "kv.stores.create"}, before)
	assert.Equal(t, before, after)
}

// The manifest service wraps its finder, which must still read every grant.
func TestAbsentWhenDisabledStillReadsGrants(t *testing.T) {
	f := &iamFinder{effective: map[string][]string{"s1": {"a.b.get"}}}

	reader, ok := AbsentWhenDisabled(f).(GrantReader)

	require.True(t, ok)
	keys, err := reader.ServiceAccountPermissions(context.Background(), "p1", "s1")
	require.NoError(t, err)
	assert.Equal(t, []string{"a.b.get"}, keys)
}

func TestBuildPlanSaysABindingToAStrongerServiceAccountWillFail(t *testing.T) {
	f := &iamFinder{
		fakeFinder: fakeFinder{live: map[string]proto.Message{
			"ServiceAccount/app": &iamv1.ServiceAccount{ServiceAccountId: "s1", Name: "app", Labels: managed()},
		}},
		refusal: "you do not hold the permission application.delete in this Project",
	}

	plan, err := BuildPlan(context.Background(), f, iamResources(t, iamManifest), consoleMark)

	require.NoError(t, err)
	assert.Contains(t, warningsOf(entry(t, plan, KindWorkloadIdentityBinding)), "apply will fail at this binding: you do not hold the permission application.delete")
	assert.NotContains(t, strings.Join(entry(t, plan, KindWorkloadIdentityBinding).Grants, "\n"), "apply will fail",
		"the plan hash must not depend on who plans")
}
