package routing

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/routingrepo"
)

var verifierNow = time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)

type recordedCheck struct {
	state string
	check DomainCheck
	next  time.Time
}

type fakeStore struct {
	due        []routingrepo.CustomDomain
	holder     *routingrepo.CustomDomain
	provisionE error
	leaseErr   error
	released   *routingrepo.CustomDomain

	checks       map[string]recordedCheck
	states       map[string]string
	reasons      map[string]string
	provisionIDs []string
	provisionArg struct {
		observed string
		keeps    bool
	}
}

func newFakeStore() *fakeStore {
	return &fakeStore{checks: map[string]recordedCheck{}, states: map[string]string{}, reasons: map[string]string{}}
}

func (f *fakeStore) LeaseDue(context.Context, int, time.Duration) ([]routingrepo.CustomDomain, error) {
	if f.leaseErr != nil {
		return nil, f.leaseErr
	}
	out := f.due
	f.due = nil
	return out, nil
}

func (f *fakeStore) FindHolder(context.Context, string) (routingrepo.CustomDomain, error) {
	if f.holder == nil {
		return routingrepo.CustomDomain{}, routingrepo.ErrNotFound
	}
	return *f.holder, nil
}

func (f *fakeStore) Provision(_ context.Context, id, observed string, keeps bool) (*routingrepo.CustomDomain, error) {
	f.provisionIDs = append(f.provisionIDs, id)
	f.provisionArg.observed, f.provisionArg.keeps = observed, keeps
	if f.provisionE != nil {
		return nil, f.provisionE
	}
	f.states[id] = "PROVISIONING"
	return f.released, nil
}

func (f *fakeStore) RecordCheck(_ context.Context, id, state string, lastCheck []byte, next time.Time) error {
	var c DomainCheck
	if err := json.Unmarshal(lastCheck, &c); err != nil {
		return err
	}
	f.checks[id] = recordedCheck{state: state, check: c, next: next}
	return nil
}

func (f *fakeStore) SetState(_ context.Context, id, state, reason string, _ *time.Time) error {
	f.states[id] = state
	f.reasons[id] = reason
	return nil
}

type fakeRealizer struct {
	realized   []string
	unrealized []string
	err        error
}

func (f *fakeRealizer) Realize(_ context.Context, d routingrepo.CustomDomain) error {
	f.realized = append(f.realized, d.ID)
	return f.err
}

func (f *fakeRealizer) Unrealize(_ context.Context, d routingrepo.CustomDomain) error {
	f.unrealized = append(f.unrealized, d.ID)
	return f.err
}

// failingSecondTXT delegates to a resolver but fails every TXT lookup after
// the first, to emulate a DNS outage that hits only the holder check.
type failingSecondTXT struct {
	Resolver
	calls int
}

func (f *failingSecondTXT) LookupTXT(ctx context.Context, name string) ([]string, error) {
	f.calls++
	if f.calls > 1 {
		return nil, &net.DNSError{Err: "i/o timeout", IsTimeout: true}
	}
	return f.Resolver.LookupTXT(ctx, name)
}

func pendingDomain(id, hostname string) routingrepo.CustomDomain {
	return routingrepo.CustomDomain{
		ID: id, Hostname: hostname, VerificationToken: "TOKEN-" + id,
		State: "PENDING_DNS", CreatedAt: verifierNow.Add(-time.Hour),
	}
}

// resolverFor builds a resolver where the listed hostnames pass both checks.
func resolverFor(passing ...routingrepo.CustomDomain) *fakeResolver {
	r := &fakeResolver{
		txt: map[string][]string{},
		ips: map[string][]netip.Addr{probeHost: addrs("192.0.2.10")},
	}
	for _, d := range passing {
		r.txt["_minerva-challenge."+d.Hostname] = []string{"minerva-verification=" + d.VerificationToken}
		r.ips[d.Hostname] = addrs("192.0.2.10")
	}
	return r
}

func newVerifier(store *fakeStore, realizer *fakeRealizer, r Resolver) *Verifier {
	c := &Checker{
		Resolver:   r,
		ProbeHost:  probeHost,
		AllowedCAA: "letsencrypt.org",
		Now:        func() time.Time { return verifierNow },
	}
	return &Verifier{Store: store, Checker: c, Realizer: realizer, Now: func() time.Time { return verifierNow }}
}

func TestVerifier_RunOnce_provisionsAVerifiedDomainAndRealizesIt(t *testing.T) {
	d := pendingDomain("d1", "www.example.com")
	store, realizer := newFakeStore(), &fakeRealizer{}
	store.due = []routingrepo.CustomDomain{d}
	v := newVerifier(store, realizer, resolverFor(d))

	n, err := v.RunOnce(context.Background())

	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, []string{"d1"}, store.provisionIDs)
	require.Equal(t, []string{"d1"}, realizer.realized)
	require.Equal(t, "PROVISIONING", store.checks["d1"].state)
	require.True(t, store.checks["d1"].check.Verified())
}

func TestVerifier_RunOnce_keepsUnverifiedDomainPendingAndBacksOff(t *testing.T) {
	d := pendingDomain("d1", "www.example.com")
	store, realizer := newFakeStore(), &fakeRealizer{}
	store.due = []routingrepo.CustomDomain{d}
	v := newVerifier(store, realizer, resolverFor()) // nothing resolves

	_, err := v.RunOnce(context.Background())

	require.NoError(t, err)
	require.Empty(t, store.provisionIDs)
	require.Empty(t, realizer.realized)
	got := store.checks["d1"]
	require.Equal(t, "PENDING_DNS", got.state)
	require.False(t, got.check.TXTOK)
	require.Equal(t, verifierNow.Add(NextCheckDelay(StatePendingDNS, time.Hour)), got.next)
}

func TestVerifier_RunOnce_expiresAnUnverifiedDomainAfterSevenDays(t *testing.T) {
	d := pendingDomain("d1", "www.example.com")
	d.CreatedAt = verifierNow.Add(-PendingExpiry)
	store := newFakeStore()
	store.due = []routingrepo.CustomDomain{d}
	v := newVerifier(store, &fakeRealizer{}, resolverFor())

	_, err := v.RunOnce(context.Background())

	require.NoError(t, err)
	require.Equal(t, "EXPIRED", store.checks["d1"].state)
}

func TestVerifier_RunOnce_marksAServedDomainMisconfiguredWhenDNSDisappears(t *testing.T) {
	d := pendingDomain("d1", "www.example.com")
	d.State = "ACTIVE"
	store, realizer := newFakeStore(), &fakeRealizer{}
	store.due = []routingrepo.CustomDomain{d}
	v := newVerifier(store, realizer, resolverFor())

	_, err := v.RunOnce(context.Background())

	require.NoError(t, err)
	require.Equal(t, "DNS_MISCONFIGURED", store.checks["d1"].state)
	require.Empty(t, realizer.unrealized, "the route must stay up (ADR-0104 3.)")
	require.Equal(t, verifierNow.Add(24*time.Hour), store.checks["d1"].next)
}

func TestVerifier_RunOnce_aDNSOutageDoesNotChangeAServedDomain(t *testing.T) {
	d := pendingDomain("d1", "www.example.com")
	d.State = "ACTIVE"
	store := newFakeStore()
	store.due = []routingrepo.CustomDomain{d}
	r := resolverFor(d)
	r.errs = map[string]error{"www.example.com": &net.DNSError{Err: "i/o timeout", IsTimeout: true}}
	v := newVerifier(store, &fakeRealizer{}, r)

	_, err := v.RunOnce(context.Background())

	require.NoError(t, err)
	require.Empty(t, store.checks, "no verdict is recorded on resolver failure")
	require.Empty(t, store.states)
}

func TestVerifier_RunOnce_refusesTheClaimWhileTheHolderStillProvesOwnership(t *testing.T) {
	holder := pendingDomain("holder", "www.example.com")
	holder.State = "ACTIVE"
	claimant := pendingDomain("claimant", "www.example.com")
	store, realizer := newFakeStore(), &fakeRealizer{}
	store.due = []routingrepo.CustomDomain{claimant}
	store.holder = &holder
	store.provisionE = routingrepo.ErrHostnameHeld
	// Both the claimant's and the holder's TXT are present.
	r := resolverFor(claimant)
	r.txt["_minerva-challenge.www.example.com"] = []string{
		"minerva-verification=TOKEN-claimant", "minerva-verification=TOKEN-holder"}
	v := newVerifier(store, realizer, r)

	_, err := v.RunOnce(context.Background())

	require.NoError(t, err)
	require.Equal(t, "holder", store.provisionArg.observed)
	require.True(t, store.provisionArg.keeps)
	require.Empty(t, realizer.realized)
	require.Equal(t, "PENDING_DNS", store.states["claimant"])
	require.Contains(t, store.reasons["claimant"], "claimed by another")
	require.NotContains(t, store.reasons["claimant"], "holder", "the holder must not be revealed")
}

func TestVerifier_RunOnce_takesOverWhenTheHoldersTXTIsGone(t *testing.T) {
	holder := pendingDomain("holder", "www.example.com")
	holder.State = "ACTIVE"
	claimant := pendingDomain("claimant", "www.example.com")
	store, realizer := newFakeStore(), &fakeRealizer{}
	store.due = []routingrepo.CustomDomain{claimant}
	store.holder = &holder
	released := holder
	released.State = "RELEASED"
	store.released = &released
	v := newVerifier(store, realizer, resolverFor(claimant)) // only claimant's TXT

	_, err := v.RunOnce(context.Background())

	require.NoError(t, err)
	require.False(t, store.provisionArg.keeps)
	require.Equal(t, []string{"holder"}, realizer.unrealized)
	require.Equal(t, []string{"claimant"}, realizer.realized)
}

func TestVerifier_RunOnce_recordsAuditEventsForBothProjectsOnATakeover(t *testing.T) {
	holder := pendingDomain("holder", "www.example.com")
	holder.State = "ACTIVE"
	holder.ProjectID = "proj-holder"
	claimant := pendingDomain("claimant", "www.example.com")
	claimant.ProjectID = "proj-claimant"
	store := newFakeStore()
	store.due = []routingrepo.CustomDomain{claimant}
	store.holder = &holder
	released := holder
	released.State = "RELEASED"
	store.released = &released
	audit := &recordingAudit{}
	v := newVerifier(store, &fakeRealizer{}, resolverFor(claimant))
	v.Audit = audit

	_, err := v.RunOnce(context.Background())

	require.NoError(t, err)
	require.Len(t, audit.events, 2)
	byProject := map[string]auditlog.Event{}
	for _, e := range audit.events {
		byProject[e.ProjectID] = e
	}
	require.Equal(t, "routing.customdomains.takeOver", byProject["proj-claimant"].Action)
	require.Equal(t, "claimant", byProject["proj-claimant"].ResourceID)
	require.Equal(t, "routing.customdomains.takenOver", byProject["proj-holder"].Action)
	require.Equal(t, "holder", byProject["proj-holder"].ResourceID)
	require.Equal(t, SystemActorID, byProject["proj-holder"].ActorID)
}

func TestVerifier_RunOnce_recordsNothingForAPlainProvision(t *testing.T) {
	d := pendingDomain("d1", "www.example.com")
	store := newFakeStore()
	store.due = []routingrepo.CustomDomain{d}
	audit := &recordingAudit{}
	v := newVerifier(store, &fakeRealizer{}, resolverFor(d))
	v.Audit = audit

	_, err := v.RunOnce(context.Background())

	require.NoError(t, err)
	require.Empty(t, audit.events)
}

func TestVerifier_RunOnce_anUnknownHolderStateNeverTriggersATakeover(t *testing.T) {
	holder := pendingDomain("holder", "www.example.com")
	holder.State = "ACTIVE"
	claimant := pendingDomain("claimant", "www.example.com")
	store := newFakeStore()
	store.due = []routingrepo.CustomDomain{claimant}
	store.holder = &holder
	r := &failingSecondTXT{Resolver: resolverFor(claimant)}
	v := newVerifier(store, &fakeRealizer{}, r)

	_, err := v.RunOnce(context.Background())

	require.NoError(t, err)
	require.Empty(t, store.provisionIDs)
}

func TestVerifier_RunOnce_retriesLaterWhenTheHolderChangedUnderneath(t *testing.T) {
	d := pendingDomain("d1", "www.example.com")
	store, realizer := newFakeStore(), &fakeRealizer{}
	store.due = []routingrepo.CustomDomain{d}
	store.provisionE = routingrepo.ErrHolderChanged
	v := newVerifier(store, realizer, resolverFor(d))

	_, err := v.RunOnce(context.Background())

	require.NoError(t, err)
	require.Empty(t, realizer.realized)
	require.Empty(t, store.states["d1"], "state is left for the next lease")
}

func TestVerifier_RunOnce_reportsRealizeFailureAfterProvisioning(t *testing.T) {
	d := pendingDomain("d1", "www.example.com")
	store := newFakeStore()
	store.due = []routingrepo.CustomDomain{d}
	realizer := &fakeRealizer{err: errors.New("apiserver down")}
	v := newVerifier(store, realizer, resolverFor(d))

	_, err := v.RunOnce(context.Background())

	require.Error(t, err)
	require.Equal(t, "PROVISIONING", store.states["d1"])
}

// The real repository must satisfy the worker's store interface.
var _ VerifierStore = (*routingrepo.CustomDomainRepository)(nil)

// countingStore counts LeaseDue calls and never has anything due.
type countingStore struct {
	*fakeStore
	leases atomic.Int32
}

func (c *countingStore) LeaseDue(context.Context, int, time.Duration) ([]routingrepo.CustomDomain, error) {
	c.leases.Add(1)
	return nil, nil
}

func TestVerifier_Run_pollsUntilTheContextIsCancelled(t *testing.T) {
	// Arrange
	store := &countingStore{fakeStore: newFakeStore()}
	v := newVerifier(store.fakeStore, &fakeRealizer{}, resolverFor())
	v.Store = store
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)

	// Act
	go func() { done <- v.Run(ctx, time.Millisecond) }()
	require.Eventually(t, func() bool { return store.leases.Load() >= 3 }, 2*time.Second, time.Millisecond)
	cancel()

	// Assert
	select {
	case err := <-done:
		require.NoError(t, err, "cancellation is a clean stop")
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after the context was cancelled")
	}
}

func TestVerifier_Run_keepsPollingAfterABatchFails(t *testing.T) {
	// Arrange
	store := newFakeStore()
	store.leaseErr = errors.New("db down")
	v := newVerifier(store, &fakeRealizer{}, resolverFor())
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	// Act
	err := v.Run(ctx, time.Millisecond)

	// Assert
	require.NoError(t, err, "a failing batch is logged, not fatal")
}
