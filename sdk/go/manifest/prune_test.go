package manifest

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// listingCluster is a fakeCluster that also lists, keyed by kind.
type listingCluster struct {
	*fakeCluster
	listed map[Kind][]proto.Message
	// listedIn overrides listed for one environment, keyed "Kind@environmentID".
	listedIn  map[string][]proto.Message
	listErr   map[Kind]error
	deleteErr error
	deleted   []string
	// workspaces are the Workspace names of each environment id.
	workspaces   map[string][]string
	workspaceErr error
}

func (l *listingCluster) List(_ context.Context, kind Kind, _, environmentID string) ([]proto.Message, error) {
	if err := l.listErr[kind]; err != nil {
		return nil, err
	}
	if in, ok := l.listedIn[string(kind)+"@"+environmentID]; ok {
		return in, nil
	}
	return l.listed[kind], nil
}

func (l *listingCluster) ListWorkspaces(_ context.Context, _, environmentID string) ([]string, error) {
	return l.workspaces[environmentID], l.workspaceErr
}

func (l *listingCluster) Delete(ctx context.Context, res Resolved, live proto.Message) error {
	if l.deleteErr != nil {
		return l.deleteErr
	}
	l.deleted = append(l.deleted, string(res.Kind)+"/"+res.Metadata.Name)
	return l.fakeCluster.Delete(ctx, res, live)
}

func app(name, manager string) *applicationv1.Application {
	a := &applicationv1.Application{Name: name}
	if manager != "" {
		a.Labels = map[string]string{ManagedByLabel: manager}
	}
	return a
}

func domain(host, manager string) *routingv1.CustomDomain {
	return &routingv1.CustomDomain{Hostname: host, EnvironmentId: "e1", Labels: map[string]string{ManagedByLabel: manager}}
}

func newListing(listed map[Kind][]proto.Message) *listingCluster {
	return &listingCluster{fakeCluster: newCluster(nil), listed: listed}
}

func declaredApp(name string) Resolved {
	return envScoped(resolved(KindApplication, name, &applicationv1.CreateApplicationRequest{}, nil))
}

var mineMark = Marking{Manager: "m"}

func TestBuildPrune_SelectsOnlyOwnMarkedUndeclaredResources(t *testing.T) {
	// Arrange
	c := newListing(map[Kind][]proto.Message{
		KindApplication:  {app("keep", "m"), app("gone", "m"), app("hand-made", ""), app("theirs", "other"), app("also-mine", "m"), app("also-mine-2", "m")},
		KindCustomDomain: {domain("a.example.com", "m")},
	})
	rs := []Resolved{declaredApp("keep")}

	// Act
	plan, err := BuildPrune(context.Background(), c, rs, mineMark, PruneOptions{})

	// Assert
	require.NoError(t, err)
	var got []string
	for _, e := range plan.Entries {
		got = append(got, string(e.Resolved.Kind)+"/"+e.Resolved.Metadata.Name)
	}
	assert.Equal(t, []string{"CustomDomain/a.example.com", "Application/gone", "Application/also-mine", "Application/also-mine-2"}, got, "domain first, then applications; unmarked and other managers are never candidates")
	assert.Equal(t, 5, plan.Managed)
}

func TestBuildPrune_IgnoresCustomDomainsOfOtherEnvironments(t *testing.T) {
	// Arrange: the project-wide domain list returns the same domain for both
	// scanned environments; it belongs to e2 only.
	inE2 := &routingv1.CustomDomain{Hostname: "b.example.com", EnvironmentId: "e2", Labels: map[string]string{ManagedByLabel: "m"}}
	c := newListing(map[Kind][]proto.Message{KindCustomDomain: {inE2}})
	other := envScoped(declaredApp("api"))
	other.EnvironmentID, other.Metadata.Environment = "e2", "staging"
	declaredDomain := envScoped(resolved(KindCustomDomain, "b.example.com", &routingv1.CreateCustomDomainRequest{}, nil))
	declaredDomain.EnvironmentID, declaredDomain.Metadata.Environment = "e2", "staging"
	rs := []Resolved{declaredApp("web"), other, declaredDomain}

	// Act
	plan, err := BuildPrune(context.Background(), c, rs, mineMark, PruneOptions{})

	// Assert
	require.NoError(t, err)
	assert.Empty(t, plan.Entries, "a domain declared in e2 must not look undeclared when scanning e1")
	assert.Equal(t, 1, plan.Managed, "and is counted once, in its own environment")
}

func TestBuildPrune_RefusesWithoutManagerOrManifestOrLister(t *testing.T) {
	c := newListing(nil)
	_, err := BuildPrune(context.Background(), c, []Resolved{declaredApp("a")}, Marking{}, PruneOptions{})
	assert.ErrorContains(t, err, "manager")
	_, err = BuildPrune(context.Background(), c, nil, mineMark, PruneOptions{})
	assert.ErrorContains(t, err, "at least one resource")
	_, err = BuildPrune(context.Background(), newCluster(nil), []Resolved{declaredApp("a")}, mineMark, PruneOptions{})
	assert.ErrorContains(t, err, "cannot list")
}

func TestPrunePlan_CheckLimit(t *testing.T) {
	tests := []struct {
		name            string
		del, managed    int
		force, wantFail bool
	}{
		{"half is allowed", 2, 4, false, false},
		{"more than half stops", 3, 4, false, true},
		{"force lifts the limit", 3, 4, true, false},
		{"nothing to delete", 0, 0, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := PrunePlan{Entries: make([]PruneEntry, tt.del), Managed: tt.managed}
			err := p.CheckLimit(tt.force)
			if tt.wantFail {
				var lim *PruneLimitError
				assert.True(t, errors.As(err, &lim))
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestApply_PruneDeletesAfterApplyingAndReportsDeleted(t *testing.T) {
	c := newListing(map[Kind][]proto.Message{
		KindApplication: {app("keep", "m"), app("gone", "m"), app("k2", "m")},
	})
	rs := []Resolved{declaredApp("keep"), declaredApp("k2")}
	c.live[key(KindApplication, "keep")] = app("keep", "m")
	c.live[key(KindApplication, "k2")] = app("k2", "m")

	res, err := Apply(context.Background(), c, c, rs, ApplyOptions{Prune: true, Marking: mineMark})

	require.NoError(t, err)
	assert.Equal(t, []string{"Application/gone"}, c.deleted)
	assert.Equal(t, StatusDeleted, res.Outcomes[len(res.Outcomes)-1].Status)
}

func TestApply_PruneLimitRefusesBeforeAnyWrite(t *testing.T) {
	c := newListing(map[Kind][]proto.Message{
		KindApplication: {app("a", "m"), app("b", "m"), app("c", "m")},
	})
	rs := []Resolved{declaredApp("new")}

	_, err := Apply(context.Background(), c, c, rs, ApplyOptions{Prune: true, Marking: mineMark})

	var lim *PruneLimitError
	require.True(t, errors.As(err, &lim))
	assert.Empty(t, c.calls, "nothing is created or deleted")
}

func TestApply_PruneFailureSkipsTheRestAndReturnsTheError(t *testing.T) {
	c := newListing(map[Kind][]proto.Message{
		KindApplication: {app("keep", "m"), app("g1", "m"), app("g2", "m")},
	})
	c.live[key(KindApplication, "keep")] = app("keep", "m")
	c.deleteErr = errors.New("boom")

	res, err := Apply(context.Background(), c, c, []Resolved{declaredApp("keep")}, ApplyOptions{Prune: true, ForcePrune: true, Marking: mineMark})

	require.ErrorContains(t, err, "boom")
	last := res.Outcomes[len(res.Outcomes)-2:]
	assert.Equal(t, []Status{StatusFailed, StatusSkipped}, []Status{last[0].Status, last[1].Status})
}

func TestApply_NoPruneFlagDeletesNothing(t *testing.T) {
	c := newListing(map[Kind][]proto.Message{KindApplication: {app("gone", "m")}})
	_, err := Apply(context.Background(), c, c, []Resolved{declaredApp("x")}, ApplyOptions{Marking: mineMark})
	require.NoError(t, err)
	assert.Empty(t, c.deleted)
}

func TestPlan_WithPruneListsDeletions(t *testing.T) {
	c := newListing(map[Kind][]proto.Message{KindApplication: {app("keep", "m"), app("gone", "m")}})
	pp, err := BuildPrune(context.Background(), c, []Resolved{declaredApp("keep")}, mineMark, PruneOptions{})
	require.NoError(t, err)

	plan := Plan{}.WithPrune(pp)

	assert.True(t, plan.HasChanges())
	var buf bytes.Buffer
	require.NoError(t, plan.WriteTable(&buf))
	assert.Contains(t, buf.String(), "gone")
	assert.Contains(t, buf.String(), "1 to delete")
}

func TestBuildPrune_DataBearingKindsGoLastInDependencyOrder(t *testing.T) {
	// Arrange
	c := newListing(map[Kind][]proto.Message{
		KindApplication:  {app("keep", "m")},
		KindBucket:       {&storagev1.Bucket{Name: "old-bucket", Labels: map[string]string{ManagedByLabel: "m"}}, &storagev1.Bucket{Name: "theirs", Labels: map[string]string{ManagedByLabel: "x"}}},
		KindTopic:        {&pubsubv1.Topic{Name: "old-topic", Labels: map[string]string{ManagedByLabel: "m"}}},
		KindSubscription: {&pubsubv1.Subscription{Name: "old-sub", Labels: map[string]string{ManagedByLabel: "m"}}},
		KindDatabase:     {&databasev1.Database{Name: "old-db", Labels: map[string]string{ManagedByLabel: "m"}}},
		KindKV:           {&kvv1.KVStore{Name: "old-kv", Labels: map[string]string{ManagedByLabel: "m"}}},
	})

	// Act
	plan, err := BuildPrune(context.Background(), c, []Resolved{declaredApp("keep")}, mineMark, PruneOptions{})

	// Assert
	require.NoError(t, err)
	var got []string
	for _, e := range plan.Entries {
		got = append(got, string(e.Resolved.Kind)+"/"+e.Resolved.Metadata.Name)
	}
	assert.Equal(t, []string{"Subscription/old-sub", "Topic/old-topic", "Database/old-db", "KVStore/old-kv", "Bucket/old-bucket"}, got, "a Subscription goes before its Topic; applications are untouched")
}

func TestBuildPrune_SkipsKindsWhoseServiceIsNotEnabled(t *testing.T) {
	// Arrange
	c := newListing(map[Kind][]proto.Message{
		KindApplication: {app("keep", "m"), app("gone", "m")},
	})
	c.listErr = map[Kind]error{
		KindCustomDomain: status.Error(codes.FailedPrecondition, `routing: service "routing" is not enabled on project p1; enable it with EnableService first`),
	}

	// Act
	plan, err := BuildPrune(context.Background(), c, []Resolved{declaredApp("keep")}, mineMark, PruneOptions{})

	// Assert
	require.NoError(t, err)
	require.Len(t, plan.Entries, 1)
	assert.Equal(t, "gone", plan.Entries[0].Resolved.Metadata.Name)
}

func TestBuildPrune_OtherListFailuresStillFail(t *testing.T) {
	// Arrange
	c := newListing(nil)
	c.listErr = map[Kind]error{
		KindCustomDomain: status.Error(codes.FailedPrecondition, "routing: something else"),
	}

	// Act
	_, err := BuildPrune(context.Background(), c, []Resolved{declaredApp("keep")}, mineMark, PruneOptions{})

	// Assert
	require.Error(t, err)
	assert.Contains(t, err.Error(), "list CustomDomain")
}

func env(name, id, manager string) *projectv1.Environment {
	e := &projectv1.Environment{Name: name, EnvironmentId: id}
	if manager != "" {
		e.Labels = map[string]string{ManagedByLabel: manager}
	}
	return e
}

// envFixture: the manifest declares an Application in prod (e1); the Project
// also has staging (e2, ours), dev (e3, another manager) and sandbox (e4, no mark).
func envFixture() (*listingCluster, []Resolved) {
	c := newListing(map[Kind][]proto.Message{
		KindEnvironment: {env("prod", "e1", "m"), env("staging", "e2", "m"), env("dev", "e3", "other"), env("sandbox", "e4", "")},
	})
	c.listedIn = map[string][]proto.Message{}
	return c, []Resolved{declaredApp("web")}
}

func entryNames(p PrunePlan) []string {
	var got []string
	for _, e := range p.Entries {
		got = append(got, string(e.Resolved.Kind)+"/"+e.Resolved.Metadata.Name)
	}
	return got
}

func TestBuildPrune_EnvironmentsAreOnlyScannedOnRequest(t *testing.T) {
	// Arrange
	c, rs := envFixture()

	// Act
	plan, err := BuildPrune(context.Background(), c, rs, mineMark, PruneOptions{})

	// Assert
	require.NoError(t, err)
	assert.Empty(t, plan.Entries)
}

func TestBuildPrune_EnvironmentCandidateIsOwnUndeclaredAndUntouched(t *testing.T) {
	// Arrange
	c, rs := envFixture()

	// Act
	plan, err := BuildPrune(context.Background(), c, rs, mineMark, PruneOptions{Environments: true})

	// Assert
	require.NoError(t, err)
	assert.Equal(t, []string{"Environment/staging"}, entryNames(plan), "prod is touched, dev and sandbox are not ours")
	assert.Equal(t, "p1", plan.Entries[0].Resolved.ProjectID)
	assert.Equal(t, 2, plan.Managed, "prod and staging carry our mark")
}

func TestBuildPrune_DeclaredEnvironmentIsNeverACandidate(t *testing.T) {
	// Arrange
	c, rs := envFixture()
	rs = append(rs, resolved(KindEnvironment, "staging", &projectv1.CreateEnvironmentRequest{}, nil))

	// Act
	plan, err := BuildPrune(context.Background(), c, rs, mineMark, PruneOptions{Environments: true})

	// Assert
	require.NoError(t, err)
	assert.Empty(t, plan.Entries)
}

func TestBuildPrune_EnvironmentWithUnownedChildIsRefused(t *testing.T) {
	tests := []struct {
		name  string
		child proto.Message
		kind  Kind
	}{
		{"unmarked application", app("hand-made", ""), KindApplication},
		{"application of another manager", app("theirs", "other"), KindApplication},
		{"unmarked database", &databasev1.Database{Name: "db"}, KindDatabase},
		{"unmarked kvstore", &kvv1.KVStore{Name: "cache"}, KindKV},
		{"unmarked volume", &applicationv1.Volume{Name: "data"}, KindVolume},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			c, rs := envFixture()
			c.listedIn[string(tt.kind)+"@e2"] = []proto.Message{app("mine", "m"), tt.child}
			if tt.kind != KindApplication {
				c.listedIn[string(tt.kind)+"@e2"] = []proto.Message{tt.child}
			}

			// Act
			_, err := BuildPrune(context.Background(), c, rs, mineMark, PruneOptions{Environments: true})

			// Assert
			var blocked *EnvironmentNotEmptyError
			require.True(t, errors.As(err, &blocked))
			assert.Equal(t, "staging", blocked.Environment)
			assert.Len(t, blocked.Children, 1)
			assert.NotContains(t, err.Error(), "mine")
		})
	}
}

func TestBuildPrune_EnvironmentWithOnlyOwnChildrenIsDeletedWithThem(t *testing.T) {
	// Arrange
	c, rs := envFixture()
	c.listedIn["Application@e2"] = []proto.Message{app("mine", "m")}
	c.listErr = map[Kind]error{KindJob: status.Error(codes.FailedPrecondition, `application: service "application" is not enabled on project p1; enable it with EnableService first`)}

	// Act
	plan, err := BuildPrune(context.Background(), c, rs, mineMark, PruneOptions{Environments: true})

	// Assert
	require.NoError(t, err)
	assert.Equal(t, []string{"Environment/staging"}, entryNames(plan), "the child goes with the Environment, not on its own")
	assert.Equal(t, []string{"Application/mine"}, plan.Entries[0].Children)
}

func TestBuildPrune_EnvironmentsGoAfterEveryOtherKind(t *testing.T) {
	// Arrange
	c, rs := envFixture()
	c.listed[KindBucket] = []proto.Message{&storagev1.Bucket{Name: "old", Labels: map[string]string{ManagedByLabel: "m"}}}

	// Act
	plan, err := BuildPrune(context.Background(), c, rs, mineMark, PruneOptions{Environments: true})

	// Assert
	require.NoError(t, err)
	assert.Equal(t, []string{"Bucket/old", "Environment/staging"}, entryNames(plan))
}

func TestApply_PruneEnvironmentsDeletesTheEnvironmentLast(t *testing.T) {
	// Arrange
	c, rs := envFixture()
	c.listed[KindApplication] = []proto.Message{app("web", "m"), app("gone", "m")}
	c.live[key(KindApplication, "web")] = app("web", "m")

	// Act
	res, err := Apply(context.Background(), c, c, rs, ApplyOptions{Prune: true, PruneEnvironments: true, ForcePrune: true, Marking: mineMark})

	// Assert
	require.NoError(t, err)
	assert.Equal(t, []string{"Application/gone", "Environment/staging"}, c.deleted)
	assert.Equal(t, StatusDeleted, res.Outcomes[len(res.Outcomes)-1].Status)
}

func TestApply_PruneEnvironmentsRefusesBeforeAnyWriteWhenAChildIsNotOurs(t *testing.T) {
	// Arrange
	c, rs := envFixture()
	c.listedIn["Application@e2"] = []proto.Message{app("hand-made", "")}

	// Act
	_, err := Apply(context.Background(), c, c, rs, ApplyOptions{Prune: true, PruneEnvironments: true, ForcePrune: true, Marking: mineMark})

	// Assert
	var blocked *EnvironmentNotEmptyError
	require.True(t, errors.As(err, &blocked))
	assert.Empty(t, c.calls)
}

func TestBuildPrune_SkipsBucketAlreadyPendingDeletion(t *testing.T) {
	// Arrange
	c := newListing(map[Kind][]proto.Message{
		KindApplication: {app("keep", "m")},
		KindBucket: {
			&storagev1.Bucket{Name: "pending", Labels: map[string]string{ManagedByLabel: "m"}, DeleteRequestTime: timestamppb.Now()},
			&storagev1.Bucket{Name: "live", Labels: map[string]string{ManagedByLabel: "m"}},
		},
	})

	// Act
	plan, err := BuildPrune(context.Background(), c, []Resolved{declaredApp("keep")}, mineMark, PruneOptions{})

	// Assert
	require.NoError(t, err)
	assert.Equal(t, []string{"Bucket/live"}, entryNames(plan))
	assert.Equal(t, 2, plan.Managed, "a bucket already awaiting purge is not counted as owned")
}

func TestBuildPrune_EnvironmentWithAWorkspaceIsRefused(t *testing.T) {
	// Arrange: a Workspace carries no mark, so it is never the manager's.
	c, rs := envFixture()
	c.workspaces = map[string][]string{"e2": {"scratch"}}

	// Act
	_, err := BuildPrune(context.Background(), c, rs, mineMark, PruneOptions{Environments: true})

	// Assert
	var blocked *EnvironmentNotEmptyError
	require.True(t, errors.As(err, &blocked))
	assert.Equal(t, []string{"Workspace/scratch"}, blocked.Children)
}

func TestBuildPrune_EnvironmentIsKeptWhenWorkspacesCannotBeListed(t *testing.T) {
	// Arrange
	c, rs := envFixture()
	c.workspaceErr = status.Error(codes.PermissionDenied, "denied")

	// Act
	_, err := BuildPrune(context.Background(), c, rs, mineMark, PruneOptions{Environments: true})

	// Assert
	require.Error(t, err)
}

// A kind added to the manifest that lives in an Environment goes when the
// Environment does, so pruning one has to look for it.
func TestEnvChildKindsCoverEveryEnvironmentScopedKind(t *testing.T) {
	// Exempt kinds hold no data and cannot be listed by Environment.
	exempt := map[Kind]bool{KindConfig: true, KindWorkloadIdentityBinding: true}
	for kind, spec := range kinds {
		if !spec.projectScoped && !exempt[kind] {
			assert.Contains(t, envChildKinds, kind)
		}
	}
}
