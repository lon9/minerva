package manifest

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

const boundSubject = "system:serviceaccount:env-e1:a1"

// identityFinder is an iamFinder that also reads releases and ServiceAccounts.
type identityFinder struct {
	iamFinder
	accounts []*iamv1.ServiceAccount
	bound    map[string][]*iamv1.WorkloadIdentityBinding // by ServiceAccount id
	current  *CurrentRelease
	err      error // of every IAM read
	reads    int
	// bindingReads counts the calls that list bindings.
	bindingReads int
}

func (f *identityFinder) CurrentRelease(context.Context, Resolved, string, string) (*CurrentRelease, error) {
	return f.current, nil
}

func (f *identityFinder) ServiceAccounts(context.Context, string) ([]*iamv1.ServiceAccount, error) {
	f.reads++
	return f.accounts, f.err
}

func (f *identityFinder) WorkloadBindings(_ context.Context, _, serviceAccountID string) ([]*iamv1.WorkloadIdentityBinding, error) {
	f.bindingReads++
	if serviceAccountID != "" {
		return f.bound[serviceAccountID], nil
	}
	var all []*iamv1.WorkloadIdentityBinding
	for _, id := range slices.Sorted(maps.Keys(f.bound)) {
		all = append(all, f.bound[id]...)
	}
	return all, nil
}

// boundApp is a running Application that ServiceAccount "ci" (id s1) is bound to.
func boundApp() *identityFinder {
	sa := &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT, PrincipalId: "s1"}
	return &identityFinder{
		iamFinder: iamFinder{
			fakeFinder: fakeFinder{live: map[string]proto.Message{"Application/api": liveApp()}},
			bindings:   []*iamv1.RoleBinding{{RoleBindingId: "b1", RoleId: "rx", Principal: sa}},
			roles:      []*iamv1.Role{{RoleId: "rx", Name: "admin", PermissionKeys: []string{"a.b.delete"}}},
		},
		accounts: []*iamv1.ServiceAccount{{ServiceAccountId: "s0", Name: "other"}, {ServiceAccountId: "s1", Name: "ci"}},
		bound: map[string][]*iamv1.WorkloadIdentityBinding{
			"s0": {{ServiceAccountId: "s0", Subject: "system:serviceaccount:env-e2:a1"}},
			"s1": {{ServiceAccountId: "s1", Subject: boundSubject}},
		},
		current: &CurrentRelease{Image: "registry.example.com/shop/api@sha256:old"},
	}
}

func releasePlan(t *testing.T, f Finder) (Plan, error) {
	t.Helper()
	return BuildPlan(context.Background(), f, []Resolved{appWithRelease(ReleaseSpec{Image: releaseImage})}, consoleMark)
}

func TestPlanShowsTheIdentityANewReleaseInherits(t *testing.T) {
	plan, err := releasePlan(t, boundApp())

	require.NoError(t, err)
	got := warningsOf(plan.Entries[0])
	assert.Contains(t, got, `ServiceAccount "ci"`)
	assert.Contains(t, got, `Role "admin": a.b.delete`)
	assert.NotContains(t, got, `"other"`, "a binding of another Environment is not this Application's")
	assert.NotEmpty(t, plan.GrantLines(), "what was confirmed is checked again by apply")
}

func TestInheritedAccessIsPartOfWhatWasConfirmed(t *testing.T) {
	shown, err := releasePlan(t, boundApp())
	require.NoError(t, err)
	wider := boundApp()
	wider.roles[0].PermissionKeys = []string{"a.b.delete", "a.b.create"}
	now, err := releasePlan(t, wider)
	require.NoError(t, err)

	before, err := PlanHash(shown)
	require.NoError(t, err)
	after, err := PlanHash(now)
	require.NoError(t, err)

	assert.NotEqual(t, before, after)
	assert.Error(t, SameGrants(shown)(now))
}

func TestPlanIsQuietAboutIdentityWhenThereIsNoneToInherit(t *testing.T) {
	for name, change := range map[string]func(*identityFinder){
		"nothing is bound":     func(f *identityFinder) { f.bound = nil },
		"a new Application":    func(f *identityFinder) { f.live = nil },
		"no image changes":     func(f *identityFinder) { f.current = &CurrentRelease{Image: releaseImage} },
		"bound to another app": func(f *identityFinder) { f.bound["s1"][0].Subject = "system:serviceaccount:env-e1:a2" },
	} {
		t.Run(name, func(t *testing.T) {
			f := boundApp()
			change(f)

			plan, err := releasePlan(t, f)

			require.NoError(t, err)
			assert.Empty(t, plan.Entries[0].Warnings)
			assert.Empty(t, plan.GrantLines())
		})
	}
}

func TestPlanReadsNoIdentityWithoutAReleaseChange(t *testing.T) {
	f := boundApp()
	f.current = &CurrentRelease{Image: releaseImage}

	_, err := releasePlan(t, f)

	require.NoError(t, err)
	assert.Zero(t, f.reads)
}

// Releasing needs no IAM permission, so not being able to read IAM must not
// stop it.
func TestPlanSaysSoWhenTheInheritedIdentityCannotBeRead(t *testing.T) {
	for name, change := range map[string]func(*identityFinder){
		"no permission": func(f *identityFinder) {
			f.err = grpcstatus.Error(codes.PermissionDenied, "no iam.serviceaccounts.read")
		},
		"no IAM client": func(f *identityFinder) { f.err = errNoGrantReader },
		"no workload identity on this install": func(f *identityFinder) {
			f.err = grpcstatus.Error(codes.Unimplemented, "not configured")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := boundApp()
			change(f)

			plan, err := releasePlan(t, f)

			require.NoError(t, err)
			assert.Contains(t, warningsOf(plan.Entries[0]), "could not be checked")
		})
	}
}

func TestPlanFailsWhenIAMIsUnavailable(t *testing.T) {
	f := boundApp()
	f.err = grpcstatus.Error(codes.Unavailable, "down")

	_, err := releasePlan(t, f)

	assert.Error(t, err)
}

// failingFinder fails one of the reads that follow the list of ServiceAccounts.
type failingFinder struct {
	*identityFinder
	rolesErr    error
	bindingsErr error
}

func (f failingFinder) WorkloadBindings(ctx context.Context, p, id string) ([]*iamv1.WorkloadIdentityBinding, error) {
	if f.bindingsErr != nil {
		return nil, f.bindingsErr
	}
	return f.identityFinder.WorkloadBindings(ctx, p, id)
}

func (f failingFinder) RoleBindings(ctx context.Context, p string) ([]*iamv1.RoleBinding, error) {
	if f.rolesErr != nil {
		return nil, f.rolesErr
	}
	return f.identityFinder.RoleBindings(ctx, p)
}

func TestPlanKeepsWhatItCouldReadOfTheInheritedAccess(t *testing.T) {
	denied := grpcstatus.Error(codes.PermissionDenied, "denied")

	t.Run("an unreadable Role is named by id", func(t *testing.T) {
		f := boundApp()
		f.bindings = append(f.bindings, &iamv1.RoleBinding{RoleId: "hidden", Principal: f.bindings[0].Principal})

		plan, err := releasePlan(t, f)

		require.NoError(t, err)
		got := strings.Join(plan.GrantLines(), "\n")
		assert.Contains(t, got, `Role "admin": a.b.delete`)
		assert.Contains(t, got, "Role hidden, which could not be read")
	})

	t.Run("unreadable RoleBindings still name the ServiceAccount", func(t *testing.T) {
		plan, err := releasePlan(t, failingFinder{identityFinder: boundApp(), rolesErr: denied})

		require.NoError(t, err)
		got := strings.Join(plan.GrantLines(), "\n")
		assert.Contains(t, got, `ServiceAccount "ci"`)
		assert.Contains(t, got, "its Roles could not be read")
	})
}

// The release may be written before the Role is narrowed, so the keys it holds
// now are part of what the new image can do.
func TestPlanShowsTheLiveAndTheDeclaredKeysOfAnInheritedRole(t *testing.T) {
	f := boundApp()
	f.roles[0].Type = iamv1.RoleType_ROLE_TYPE_CUSTOM
	f.roles[0].Labels = managed()
	f.live["Role/admin"] = f.roles[0]
	role := resolved(KindRole, "admin", &iamv1.CreateCustomRoleRequest{ProjectId: "p1", Name: "admin", PermissionKeys: []string{"a.b.get"}}, nil)

	plan, err := BuildPlan(context.Background(), f, []Resolved{appWithRelease(ReleaseSpec{Image: releaseImage}), role}, consoleMark)

	require.NoError(t, err)
	assert.Contains(t, warningsOf(plan.Entries[0]), "a.b.delete, a.b.get")
}

// boundJob is an existing Job that ServiceAccount "ci" (id s1) is bound to.
func boundJob() *identityFinder {
	f := boundApp()
	f.live = map[string]proto.Message{"Job/sync": &applicationv1.Job{
		JobId: "a1", Name: "sync",
		Settings: &applicationv1.JobSettings{
			BuildId: "b1", ConfigRef: "c-1", Schedule: "0 * * * *",
			Container: &applicationv1.JobContainer{Args: []string{"--once"}},
		},
	}}
	return f
}

func jobPlan(t *testing.T, f Finder, settings *applicationv1.JobSettings) (Plan, error) {
	t.Helper()
	job := envScoped(resolved(KindJob, "sync", &applicationv1.CreateJobRequest{Settings: settings}, nil))
	return BuildPlan(context.Background(), f, []Resolved{job}, consoleMark)
}

func TestPlanShowsTheIdentityAChangedJobInherits(t *testing.T) {
	for name, settings := range map[string]*applicationv1.JobSettings{
		"its build":     {BuildId: "b2"},
		"its arguments": {Container: &applicationv1.JobContainer{Args: []string{"--all"}}},
		"its command":   {Container: &applicationv1.JobContainer{Command: []string{"sh"}}},
		"its env":       {Container: &applicationv1.JobContainer{Env: []*applicationv1.EnvVar{{Name: "A", Value: "1"}}}},
		"its Config":    {ConfigRef: "c-2"},
	} {
		t.Run(name, func(t *testing.T) {
			plan, err := jobPlan(t, boundJob(), settings)

			require.NoError(t, err)
			got := warningsOf(plan.Entries[0])
			assert.Contains(t, got, `the changed Job runs as ServiceAccount "ci", already bound to this Job`)
			assert.Contains(t, got, `Role "admin": a.b.delete`)
			assert.NotEmpty(t, plan.GrantLines())
		})
	}
}

func TestPlanReadsNoIdentityWhenAJobRunsTheSameThing(t *testing.T) {
	for name, settings := range map[string]*applicationv1.JobSettings{
		"nothing changes":   {BuildId: "b1", ConfigRef: "c-1"},
		"only the schedule": {Schedule: "0 0 * * *"},
		"only a time limit": {ActiveDeadlineSeconds: 60},
	} {
		t.Run(name, func(t *testing.T) {
			f := boundJob()

			plan, err := jobPlan(t, f, settings)

			require.NoError(t, err)
			assert.Empty(t, plan.GrantLines())
			assert.Zero(t, f.reads)
		})
	}
}

func TestPlanSaysSoWhenAChangedJobsIdentityCannotBeRead(t *testing.T) {
	f := boundJob()
	f.err = grpcstatus.Error(codes.PermissionDenied, "denied")

	plan, err := jobPlan(t, f, &applicationv1.JobSettings{BuildId: "b2"})

	require.NoError(t, err)
	assert.Contains(t, warningsOf(plan.Entries[0]), "if a ServiceAccount is bound to this Job")
}

const bindExistingApp = `apiVersion: minerva.dev/v1
kind: ServiceAccount
metadata: {name: app}
---
apiVersion: minerva.dev/v1
kind: Application
metadata: {name: api, environment: prod}
---
apiVersion: minerva.dev/v1
kind: WorkloadIdentityBinding
metadata: {name: w, environment: prod}
refs: {serviceAccount: app, application: api}
`

// A workload acts as one ServiceAccount only, so the apply would fail after
// having written everything before the binding.
func TestPlanRefusesAWorkloadBoundToAnotherServiceAccount(t *testing.T) {
	for name, declared := range map[string]proto.Message{
		"a ServiceAccount to create": nil,
		"an existing one":            &iamv1.ServiceAccount{ServiceAccountId: "s0", Name: "app", Labels: managed()},
	} {
		t.Run(name, func(t *testing.T) {
			f := boundApp()
			f.bound["s0"] = nil
			if declared != nil {
				f.live["ServiceAccount/app"] = declared
			}

			_, err := BuildPlan(context.Background(), f, iamResources(t, bindExistingApp), consoleMark)

			assert.ErrorContains(t, err, `already bound to ServiceAccount "ci"`)
		})
	}
}

func TestPlanBindsAWorkloadNothingElseIsBoundTo(t *testing.T) {
	f := boundApp()
	f.bound = nil

	_, err := BuildPlan(context.Background(), f, iamResources(t, bindExistingApp), consoleMark)

	require.NoError(t, err)
}

// Resources of the same name in two Environments must not stand for each other
// in what the CLI compares before it applies.
func TestGrantLinesNameTheEnvironment(t *testing.T) {
	plan, err := jobPlan(t, boundJob(), &applicationv1.JobSettings{BuildId: "b2"})

	require.NoError(t, err)
	require.NotEmpty(t, plan.GrantLines())
	assert.True(t, strings.HasPrefix(plan.GrantLines()[0], `Job "sync" in Environment "prod": `), plan.GrantLines()[0])
}

// Applying the same manifest again must not be refused by its own binding.
func TestPlanAcceptsTheBindingThatAlreadyExists(t *testing.T) {
	f := boundApp()
	f.live["ServiceAccount/app"] = &iamv1.ServiceAccount{ServiceAccountId: "s1", Name: "app", Labels: managed()}
	f.live["WorkloadIdentityBinding/w"] = f.bound["s1"][0]

	plan, err := BuildPlan(context.Background(), f, iamResources(t, bindExistingApp), consoleMark)

	require.NoError(t, err)
	assert.Equal(t, ActionNone, entry(t, plan, KindWorkloadIdentityBinding).Change.Action)
}

func TestPlanSaysSoWhenItCannotTellWhetherAWorkloadIsBound(t *testing.T) {
	denied := grpcstatus.Error(codes.PermissionDenied, "denied")
	f := failingFinder{identityFinder: boundApp(), bindingsErr: denied}

	plan, err := BuildPlan(context.Background(), f, iamResources(t, bindExistingApp), consoleMark)

	require.NoError(t, err)
	assert.Contains(t, warningsOf(entry(t, plan, KindWorkloadIdentityBinding)), "could not be checked")
}

func TestPlanShowsWhatAnInheritedAccountHasThroughGroups(t *testing.T) {
	f := boundApp()
	f.effective = map[string][]string{"s1": {"a.b.delete", "g.h.create"}}

	plan, err := releasePlan(t, f)

	require.NoError(t, err)
	got := strings.Join(plan.GrantLines(), "\n")
	assert.Contains(t, got, "besides the keys listed here: g.h.create")

	t.Run("a Group alone is enough", func(t *testing.T) {
		f := boundApp()
		f.bindings = nil
		f.effective = map[string][]string{"s1": {"g.h.create"}}

		plan, err := releasePlan(t, f)

		require.NoError(t, err)
		assert.Contains(t, strings.Join(plan.GrantLines(), "\n"), "besides the keys listed here: g.h.create")
	})
}

type noEffective struct{ *identityFinder }

func (noEffective) ServiceAccountPermissions(context.Context, string, string) ([]string, error) {
	return nil, grpcstatus.Error(codes.PermissionDenied, "denied")
}

func TestPlanSaysSoWhenWhatGroupsGiveCannotBeRead(t *testing.T) {
	plan, err := releasePlan(t, noEffective{boundApp()})

	require.NoError(t, err)
	got := strings.Join(plan.GrantLines(), "\n")
	assert.Contains(t, got, `Role "admin": a.b.delete`)
	assert.Contains(t, got, "from Groups could not be checked")
}

// One read lists every binding, however many ServiceAccounts the Project has.
func TestPlanListsTheBindingsOnce(t *testing.T) {
	f := boundApp()

	_, err := releasePlan(t, f)

	require.NoError(t, err)
	assert.Equal(t, 1, f.bindingReads)
}

// A binding whose account is not in the list must not read as no access.
func TestPlanNamesAnUnlistedAccountByItsID(t *testing.T) {
	f := boundApp()
	f.accounts = nil

	plan, err := releasePlan(t, f)

	require.NoError(t, err)
	assert.Contains(t, warningsOf(plan.Entries[0]), `ServiceAccount "s1"`)
}
