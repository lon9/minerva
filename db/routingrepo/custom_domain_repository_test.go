package routingrepo_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/routing/dbtest"
	"github.com/lon9/minerva/db/routingrepo"
)

func newRepo(t *testing.T) *routingrepo.CustomDomainRepository {
	t.Helper()
	return routingrepo.NewCustomDomainRepository(dbtest.NewPostgres(t))
}

func newDomain(projectID, hostname string) routingrepo.NewCustomDomain {
	return routingrepo.NewCustomDomain{
		ProjectID:         projectID,
		EnvironmentID:     uuid.New().String(),
		TargetKind:        routingrepo.TargetKindApplication,
		TargetID:          uuid.New().String(),
		ClusterID:         "cluster-1",
		Hostname:          hostname,
		VerificationToken: "token-" + hostname,
	}
}

func mustCreate(t *testing.T, r *routingrepo.CustomDomainRepository, n routingrepo.NewCustomDomain) routingrepo.CustomDomain {
	t.Helper()
	d, err := r.Create(context.Background(), n)
	require.NoError(t, err)
	return d
}

func mustProvision(t *testing.T, r *routingrepo.CustomDomainRepository, id string) {
	t.Helper()
	_, err := r.Provision(context.Background(), id, "", false)
	require.NoError(t, err)
}

func TestCustomDomainRepository_CreateThenGetRoundTrips(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	n := newDomain(uuid.New().String(), "www.example.com")

	created, err := r.Create(ctx, n)
	require.NoError(t, err)
	got, err := r.Get(ctx, n.ProjectID, created.ID)

	require.NoError(t, err)
	require.Equal(t, created, got)
	require.Equal(t, "PENDING_DNS", got.State)
	require.Equal(t, n.Hostname, got.Hostname)
	require.Equal(t, n.VerificationToken, got.VerificationToken)
	require.Equal(t, n.ClusterID, got.ClusterID)
	require.Nil(t, got.VerifiedAt)
}

func TestCustomDomainRepository_GetFromAnotherProjectIsNotFound(t *testing.T) {
	r := newRepo(t)
	d := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))

	_, err := r.Get(context.Background(), uuid.New().String(), d.ID)

	require.ErrorIs(t, err, routingrepo.ErrNotFound)
}

func TestCustomDomainRepository_PendingClaimsDoNotBlockEachOther(t *testing.T) {
	r := newRepo(t)

	mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))
	_, err := r.Create(context.Background(), newDomain(uuid.New().String(), "www.example.com"))

	require.NoError(t, err)
}

func TestCustomDomainRepository_ListFiltersAndPages(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	project := uuid.New().String()
	appA := uuid.New().String()
	for i := range 3 {
		n := newDomain(project, fmt.Sprintf("a%d.example.com", i))
		n.TargetID = appA
		mustCreate(t, r, n)
	}
	mustCreate(t, r, newDomain(project, "b.example.com"))
	mustCreate(t, r, newDomain(uuid.New().String(), "other-project.example.com"))

	var seen []string
	token := ""
	for {
		page, next, err := r.List(ctx, routingrepo.ListFilter{ProjectID: project, TargetKind: routingrepo.TargetKindApplication, TargetID: appA}, 2, token)
		require.NoError(t, err)
		require.LessOrEqual(t, len(page), 2)
		for _, d := range page {
			seen = append(seen, d.Hostname)
		}
		if next == "" {
			break
		}
		token = next
	}

	require.ElementsMatch(t, []string{"a0.example.com", "a1.example.com", "a2.example.com"}, seen)
}

func TestCustomDomainRepository_ListFiltersByHostname(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	project := uuid.New().String()
	mustCreate(t, r, newDomain(project, "a.example.com"))
	want := mustCreate(t, r, newDomain(project, "b.example.com"))

	page, _, err := r.List(ctx, routingrepo.ListFilter{ProjectID: project, Hostname: "b.example.com"}, 10, "")

	require.NoError(t, err)
	require.Len(t, page, 1)
	require.Equal(t, want.ID, page[0].ID)
}

func TestCustomDomainRepository_ListExcludesReleasedDomains(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	project := uuid.New().String()
	live := mustCreate(t, r, newDomain(project, "live.example.com"))
	gone := mustCreate(t, r, newDomain(project, "gone.example.com"))
	require.NoError(t, r.SetState(ctx, gone.ID, "RELEASED", "", nil))

	page, _, err := r.List(ctx, routingrepo.ListFilter{ProjectID: project}, 10, "")

	require.NoError(t, err)
	require.Len(t, page, 1)
	require.Equal(t, live.ID, page[0].ID)
}

func TestCustomDomainRepository_CountLiveByApplicationAndProject(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	project := uuid.New().String()
	app := uuid.New().String()
	for i := range 2 {
		n := newDomain(project, fmt.Sprintf("live%d.example.com", i))
		n.TargetID = app
		mustCreate(t, r, n)
	}
	released := newDomain(project, "gone.example.com")
	released.TargetID = app
	gone := mustCreate(t, r, released)
	require.NoError(t, r.SetState(ctx, gone.ID, "RELEASED", "", nil))
	mustCreate(t, r, newDomain(project, "other-app.example.com"))

	byApp, err := r.CountLive(ctx, routingrepo.ListFilter{ProjectID: project, TargetKind: routingrepo.TargetKindApplication, TargetID: app})
	require.NoError(t, err)
	byProject, err := r.CountLive(ctx, routingrepo.ListFilter{ProjectID: project})
	require.NoError(t, err)

	require.Equal(t, 2, byApp)
	require.Equal(t, 3, byProject)
}

func TestCustomDomainRepository_LeaseDueReturnsEachRowOnce(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	for i := range 3 {
		mustCreate(t, r, newDomain(uuid.New().String(), fmt.Sprintf("d%d.example.com", i)))
	}

	first, err := r.LeaseDue(ctx, 10, time.Minute)
	require.NoError(t, err)
	second, err := r.LeaseDue(ctx, 10, time.Minute)
	require.NoError(t, err)

	require.Len(t, first, 3)
	require.Empty(t, second)
}

func TestCustomDomainRepository_LeaseDueSkipsTerminalAndFutureRows(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	expired := mustCreate(t, r, newDomain(uuid.New().String(), "expired.example.com"))
	require.NoError(t, r.SetState(ctx, expired.ID, "EXPIRED", "unverified", nil))
	later := mustCreate(t, r, newDomain(uuid.New().String(), "later.example.com"))
	require.NoError(t, r.RecordCheck(ctx, later.ID, "PENDING_DNS", []byte(`{}`), time.Now().Add(time.Hour)))
	prov := mustCreate(t, r, newDomain(uuid.New().String(), "prov.example.com"))
	mustProvision(t, r, prov.ID)

	got, err := r.LeaseDue(ctx, 10, time.Minute)

	require.NoError(t, err)
	require.Empty(t, got)
}

func TestCustomDomainRepository_LeaseDueIsSafeAcrossConcurrentWorkers(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	const total = 20
	for i := range total {
		mustCreate(t, r, newDomain(uuid.New().String(), fmt.Sprintf("c%d.example.com", i)))
	}

	var mu sync.Mutex
	seen := map[string]int{}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			rows, err := r.LeaseDue(ctx, 7, time.Minute)
			if err != nil {
				t.Errorf("lease: %v", err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, d := range rows {
				seen[d.ID]++
			}
		})
	}
	wg.Wait()

	require.Len(t, seen, total)
	for id, n := range seen {
		require.Equal(t, 1, n, id)
	}
}

func TestCustomDomainRepository_RecordCheckStoresStateResultAndSchedule(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	d := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))
	next := time.Now().Add(time.Hour).Truncate(time.Microsecond)

	require.NoError(t, r.RecordCheck(ctx, d.ID, "PENDING_DNS", []byte(`{"txt_ok":true}`), next))
	got, err := r.Get(ctx, d.ProjectID, d.ID)

	require.NoError(t, err)
	require.JSONEq(t, `{"txt_ok":true}`, string(got.LastCheck))
	require.WithinDuration(t, next, got.NextCheckAt, time.Millisecond)
}

func TestCustomDomainRepository_ProvisionWithoutHolderMovesToProvisioning(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	d := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))

	released, err := r.Provision(ctx, d.ID, "", false)
	got, getErr := r.Get(ctx, d.ProjectID, d.ID)

	require.NoError(t, err)
	require.Nil(t, released)
	require.NoError(t, getErr)
	require.Equal(t, "PROVISIONING", got.State)
	require.NotNil(t, got.VerifiedAt)
}

func TestCustomDomainRepository_ProvisionRefusedWhileHolderKeepsItsTXT(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	holder := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))
	mustProvision(t, r, holder.ID)
	claimant := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))

	_, err := r.Provision(ctx, claimant.ID, holder.ID, true)

	require.ErrorIs(t, err, routingrepo.ErrHostnameHeld)
	got, getErr := r.Get(ctx, claimant.ProjectID, claimant.ID)
	require.NoError(t, getErr)
	require.Equal(t, "PENDING_DNS", got.State)
}

func TestCustomDomainRepository_ProvisionTakesOverWhenHolderLostItsTXT(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	holder := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))
	mustProvision(t, r, holder.ID)
	claimant := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))

	released, err := r.Provision(ctx, claimant.ID, holder.ID, false)

	require.NoError(t, err)
	require.NotNil(t, released)
	require.Equal(t, holder.ID, released.ID)
	require.Equal(t, "RELEASED", released.State)
	gotHolder, _ := r.Get(ctx, holder.ProjectID, holder.ID)
	gotClaimant, _ := r.Get(ctx, claimant.ProjectID, claimant.ID)
	require.Equal(t, "RELEASED", gotHolder.State)
	require.Equal(t, "PROVISIONING", gotClaimant.State)
}

func TestCustomDomainRepository_ProvisionReportsHolderChangedWhenObservationIsStale(t *testing.T) {
	r := newRepo(t)
	holder := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))
	mustProvision(t, r, holder.ID)
	claimant := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))

	// The caller observed "no holder" but one appeared meanwhile.
	_, err := r.Provision(context.Background(), claimant.ID, "", false)

	require.ErrorIs(t, err, routingrepo.ErrHolderChanged)
}

func TestCustomDomainRepository_ProvisionRequiresPendingDNS(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	d := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))
	require.NoError(t, r.SetState(ctx, d.ID, "EXPIRED", "unverified", nil))

	_, err := r.Provision(ctx, d.ID, "", false)

	require.ErrorIs(t, err, routingrepo.ErrInvalidState)
}

func TestCustomDomainRepository_FindHolderReturnsOnlyHoldingStates(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))

	_, err := r.FindHolder(ctx, "www.example.com")
	require.ErrorIs(t, err, routingrepo.ErrNotFound)

	other := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))
	mustProvision(t, r, other.ID)
	got, err := r.FindHolder(ctx, "www.example.com")

	require.NoError(t, err)
	require.Equal(t, other.ID, got.ID)
}

func TestCustomDomainRepository_SetStateRecordsReasonAndDeletionTime(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	d := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))
	now := time.Now()

	require.NoError(t, r.SetState(ctx, d.ID, "FAILED", "acme rejected", &now))
	got, err := r.Get(ctx, d.ProjectID, d.ID)

	require.NoError(t, err)
	require.Equal(t, "FAILED", got.State)
	require.Equal(t, "acme rejected", got.FailureReason)
	require.NotNil(t, got.DeletedAt)
}

func TestCustomDomainRepository_SetStateUnknownIDIsNotFound(t *testing.T) {
	r := newRepo(t)

	err := r.SetState(context.Background(), uuid.New().String(), "FAILED", "x", nil)

	require.ErrorIs(t, err, routingrepo.ErrNotFound)
}

func TestCustomDomainRepository_ListAllSearchesAcrossProjects(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := newRepo(t)
	projectA, projectB := uuid.New().String(), uuid.New().String()
	a := mustCreate(t, r, newDomain(projectA, "a.example.com"))
	b := mustCreate(t, r, newDomain(projectB, "b.example.com"))
	released := mustCreate(t, r, newDomain(projectB, "gone.example.com"))
	require.NoError(t, r.SetState(ctx, released.ID, "RELEASED", "", nil))

	// Act
	all, _, err := r.ListAll(ctx, routingrepo.AllFilter{}, 50, "")
	require.NoError(t, err)
	byHost, _, err := r.ListAll(ctx, routingrepo.AllFilter{Hostname: "b.example.com"}, 50, "")
	require.NoError(t, err)
	byProject, _, err := r.ListAll(ctx, routingrepo.AllFilter{ProjectID: projectA}, 50, "")
	require.NoError(t, err)
	byState, _, err := r.ListAll(ctx, routingrepo.AllFilter{State: "RELEASED"}, 50, "")
	require.NoError(t, err)

	// Assert
	require.ElementsMatch(t, []string{a.ID, b.ID}, ids(all), "released domains are hidden unless asked for")
	require.Equal(t, []string{b.ID}, ids(byHost))
	require.Equal(t, []string{a.ID}, ids(byProject))
	require.Equal(t, []string{released.ID}, ids(byState))
}

func ids(ds []routingrepo.CustomDomain) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = d.ID
	}
	return out
}

func TestCustomDomainRepository_TransitionStateOnlyAppliesFromTheExpectedState(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	d := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))
	mustProvision(t, r, d.ID)

	stale, err := r.TransitionState(ctx, d.ID, "ACTIVE", "DELETING", "", nil)
	require.NoError(t, err)
	applied, err := r.TransitionState(ctx, d.ID, "PROVISIONING", "ACTIVE", "", nil)
	require.NoError(t, err)

	require.False(t, stale, "the domain was not ACTIVE")
	require.True(t, applied)
	got, err := r.Get(ctx, d.ProjectID, d.ID)
	require.NoError(t, err)
	require.Equal(t, "ACTIVE", got.State)
}

func TestCustomDomainRepository_CountByStateGroupsEveryDomainByItsState(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	project := uuid.New().String()
	mustCreate(t, r, newDomain(project, "a.example.com"))
	mustCreate(t, r, newDomain(project, "b.example.com"))
	active := mustCreate(t, r, newDomain(uuid.New().String(), "c.example.com"))
	mustProvision(t, r, active.ID)
	require.NoError(t, r.SetState(ctx, active.ID, "ACTIVE", "", nil))

	got, err := r.CountByState(ctx)

	require.NoError(t, err)
	require.Equal(t, map[string]int{"PENDING_DNS": 2, "ACTIVE": 1}, got)
}

func TestCustomDomainRepository_CountByStateIsEmptyWithoutDomains(t *testing.T) {
	r := newRepo(t)

	got, err := r.CountByState(context.Background())

	require.NoError(t, err)
	require.Empty(t, got)
}

func TestCustomDomainRepository_MarkExpiryNotifiedRecordsEachCertificateOnce(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	d := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))
	mustProvision(t, r, d.ID)
	require.NoError(t, r.SetState(ctx, d.ID, "ACTIVE", "", nil))
	first := time.Now().Add(10 * 24 * time.Hour).UTC().Round(time.Second)

	firstMark, err := r.MarkExpiryNotified(ctx, d.ID, first)
	require.NoError(t, err)
	again, err := r.MarkExpiryNotified(ctx, d.ID, first)
	require.NoError(t, err)
	renewed, err := r.MarkExpiryNotified(ctx, d.ID, first.Add(60*24*time.Hour))
	require.NoError(t, err)

	require.True(t, firstMark)
	require.False(t, again, "the same certificate is announced once")
	require.True(t, renewed, "a new certificate that is also about to expire is announced again")
}

func TestCustomDomainRepository_MarkExpiryNotifiedIgnoresDomainsThatAreNotActive(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	d := mustCreate(t, r, newDomain(uuid.New().String(), "www.example.com"))

	marked, err := r.MarkExpiryNotified(ctx, d.ID, time.Now().Add(time.Hour))

	require.NoError(t, err)
	require.False(t, marked)
}

func TestCustomDomainRepository_FiltersByTargetKind(t *testing.T) {
	// Arrange: an Application and a Function that happen to share an id
	ctx := context.Background()
	r := newRepo(t)
	project := uuid.New().String()
	shared := "same-id"
	app := newDomain(project, "app.example.com")
	app.TargetID = shared
	mustCreate(t, r, app)
	fn := newDomain(project, "fn.example.com")
	fn.TargetKind, fn.TargetID = routingrepo.TargetKindFunction, shared
	created := mustCreate(t, r, fn)

	// Act
	page, _, err := r.List(ctx, routingrepo.ListFilter{ProjectID: project, TargetKind: routingrepo.TargetKindFunction, TargetID: shared}, 10, "")
	n, countErr := r.CountLive(ctx, routingrepo.ListFilter{ProjectID: project, TargetKind: routingrepo.TargetKindFunction, TargetID: shared})

	// Assert
	require.NoError(t, err)
	require.NoError(t, countErr)
	require.Len(t, page, 1)
	require.Equal(t, created.ID, page[0].ID)
	require.Equal(t, routingrepo.TargetKindFunction, page[0].TargetKind)
	require.Equal(t, 1, n)
}
