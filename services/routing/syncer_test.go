package routing

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/routingrepo"
	"github.com/lon9/minerva/pkg/platformevents"
)

type syncStore struct {
	rows    map[string][]routingrepo.CustomDomain // by state
	states  map[string]string
	reasons map[string]string
	deleted map[string]*time.Time
	// current overrides the stored state a transition is checked against, to play a concurrent change.
	current  map[string]string
	notified map[string]time.Time
}

func newSyncStore(rows ...routingrepo.CustomDomain) *syncStore {
	s := &syncStore{rows: map[string][]routingrepo.CustomDomain{}, states: map[string]string{}, reasons: map[string]string{}, deleted: map[string]*time.Time{}, current: map[string]string{}}
	for _, r := range rows {
		s.rows[r.State] = append(s.rows[r.State], r)
	}
	return s
}

func (s *syncStore) ListAll(_ context.Context, f routingrepo.AllFilter, _ int, _ string) ([]routingrepo.CustomDomain, string, error) {
	return s.rows[f.State], "", nil
}

func (s *syncStore) MarkExpiryNotified(_ context.Context, id string, notAfter time.Time) (bool, error) {
	if s.notified == nil {
		s.notified = map[string]time.Time{}
	}
	if prev, ok := s.notified[id]; ok && prev.Equal(notAfter) {
		return false, nil
	}
	s.notified[id] = notAfter
	return true, nil
}

func (s *syncStore) TransitionState(_ context.Context, id, from, to, reason string, deletedAt *time.Time) (bool, error) {
	if s.current[id] != "" && s.current[id] != from {
		return false, nil
	}
	s.states[id], s.reasons[id], s.deleted[id] = to, reason, deletedAt
	return true, nil
}

type fakeReader struct {
	byID map[string]Realization
	err  error
}

func (f fakeReader) Realization(_ context.Context, d routingrepo.CustomDomain) (Realization, error) {
	return f.byID[d.ID], f.err
}

type countingRealizer struct {
	realized, unrealized []string
	unrealizeErr         error
}

func (r *countingRealizer) Realize(_ context.Context, d routingrepo.CustomDomain) error {
	r.realized = append(r.realized, d.ID)
	return nil
}

func (r *countingRealizer) Unrealize(_ context.Context, d routingrepo.CustomDomain) error {
	r.unrealized = append(r.unrealized, d.ID)
	return r.unrealizeErr
}

type appsByID map[string]error

func (a appsByID) Lookup(_ context.Context, _, _ string, target Target) (TargetInfo, error) {
	return TargetInfo{Hostname: "h"}, a[target.ID]
}

func domainIn(id, state string) routingrepo.CustomDomain {
	return routingrepo.CustomDomain{ID: id, TargetKind: routingrepo.TargetKindApplication, TargetID: "app-" + id, State: state, Hostname: id + ".example.com"}
}

func newSyncer(store *syncStore, reader fakeReader, realizer *countingRealizer, apps appsByID) *Syncer {
	return &Syncer{Store: store, Reader: reader, Realizer: realizer, Targets: apps, Now: func() time.Time { return verifierNow }}
}

func TestSyncer_marksAProvisioningDomainActiveOnceTheClusterReportsItReady(t *testing.T) {
	// Arrange
	store := newSyncStore(domainIn("a", "PROVISIONING"), domainIn("b", "PROVISIONING"))
	reader := fakeReader{byID: map[string]Realization{"a": {Exists: true, Ready: true}, "b": {Exists: true}}}
	s := newSyncer(store, reader, &countingRealizer{}, nil)

	// Act
	err := s.SyncOnce(context.Background())

	// Assert
	require.NoError(t, err)
	require.Equal(t, "ACTIVE", store.states["a"])
	require.NotContains(t, store.states, "b", "not ready yet")
}

func TestSyncer_recreatesAMissingCRDForAProvisioningDomain(t *testing.T) {
	// Arrange: the verifier's Realize failed after the row moved to PROVISIONING
	store := newSyncStore(domainIn("a", "PROVISIONING"))
	realizer := &countingRealizer{}
	s := newSyncer(store, fakeReader{}, realizer, nil)

	// Act
	err := s.SyncOnce(context.Background())

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"a"}, realizer.realized)
	require.NotContains(t, store.states, "a")
}

func TestSyncer_releasesADeletingDomainOnlyAfterItsCRDIsGone(t *testing.T) {
	// Arrange
	store := newSyncStore(domainIn("gone", "DELETING"), domainIn("lingering", "DELETING"))
	reader := fakeReader{byID: map[string]Realization{"lingering": {Exists: true}}}
	realizer := &countingRealizer{}
	s := newSyncer(store, reader, realizer, nil)

	// Act
	err := s.SyncOnce(context.Background())

	// Assert
	require.NoError(t, err)
	require.Equal(t, "RELEASED", store.states["gone"])
	require.Equal(t, &verifierNow, store.deleted["gone"])
	require.NotContains(t, store.states, "lingering", "the finalizer has not finished")
	require.Equal(t, []string{"lingering"}, realizer.unrealized, "deletion is retried for the lingering one")
}

func TestSyncer_aFailingDomainDoesNotStopTheRest(t *testing.T) {
	// Arrange
	store := newSyncStore(domainIn("a", "PROVISIONING"), domainIn("b", "PROVISIONING"))
	reader := fakeReader{byID: map[string]Realization{"b": {Exists: true, Ready: true}}}
	s := newSyncer(store, reader, &countingRealizer{}, nil)
	failing := &failOnce{fakeReader: reader, failID: "a"}
	s.Reader = failing

	// Act
	err := s.SyncOnce(context.Background())

	// Assert
	require.Error(t, err)
	require.Equal(t, "ACTIVE", store.states["b"])
}

type failOnce struct {
	fakeReader
	failID string
}

func (f *failOnce) Realization(ctx context.Context, d routingrepo.CustomDomain) (Realization, error) {
	if d.ID == f.failID {
		return Realization{}, errors.New("cluster unreachable")
	}
	return f.fakeReader.Realization(ctx, d)
}

func TestSyncer_sweepReleasesServedDomainsWhoseApplicationIsGone(t *testing.T) {
	// Arrange
	store := newSyncStore(domainIn("act", "ACTIVE"), domainIn("prov", "PROVISIONING"), domainIn("mis", "DNS_MISCONFIGURED"), domainIn("kept", "ACTIVE"))
	apps := appsByID{"app-act": ErrTargetNotFound, "app-prov": ErrTargetNotFound, "app-mis": ErrTargetNotFound}
	realizer := &countingRealizer{}
	s := newSyncer(store, fakeReader{}, realizer, apps)

	// Act
	err := s.SweepOnce(context.Background())

	// Assert
	require.NoError(t, err)
	for _, id := range []string{"act", "prov", "mis"} {
		require.Equal(t, "DELETING", store.states[id], "released only once the CRD is gone: "+id)
		require.NotEmpty(t, store.reasons[id])
		require.Nil(t, store.deleted[id])
	}
	require.ElementsMatch(t, []string{"act", "prov", "mis"}, realizer.unrealized)
	require.NotContains(t, store.states, "kept")
}

func TestSyncer_sweepKeepsTheClaimWhenTheApplicationCannotBeLookedUp(t *testing.T) {
	// Arrange: a cluster outage must not release anybody's domain
	store := newSyncStore(domainIn("a", "ACTIVE"))
	s := newSyncer(store, fakeReader{}, &countingRealizer{}, appsByID{"app-a": errors.New("timeout")})

	// Act
	err := s.SweepOnce(context.Background())

	// Assert
	require.Error(t, err)
	require.NotContains(t, store.states, "a")
}

func TestSyncer_sweepKeepsTheClaimWhenTheCRDCannotBeRemoved(t *testing.T) {
	// Arrange
	store := newSyncStore(domainIn("a", "ACTIVE"))
	realizer := &countingRealizer{unrealizeErr: errors.New("forbidden")}
	s := newSyncer(store, fakeReader{}, realizer, appsByID{"app-a": ErrTargetNotFound})

	// Act
	err := s.SweepOnce(context.Background())

	// Assert: releasing the hostname while its route still exists would let another project claim it
	require.Error(t, err)
	require.NotContains(t, store.states, "a")
}

func TestSyncer_doesNotResurrectADomainThatChangedStateMeanwhile(t *testing.T) {
	// Arrange: the user deleted it after the syncer listed it as PROVISIONING
	store := newSyncStore(domainIn("a", "PROVISIONING"))
	store.current["a"] = "DELETING"
	reader := fakeReader{byID: map[string]Realization{"a": {Exists: true, Ready: true}}}
	s := newSyncer(store, reader, &countingRealizer{}, nil)

	// Act
	err := s.SyncOnce(context.Background())

	// Assert
	require.NoError(t, err)
	require.NotContains(t, store.states, "a")
}

type recordingNotifications struct{ events []platformevents.Event }

func (r *recordingNotifications) Record(_ context.Context, e platformevents.Event) {
	r.events = append(r.events, e)
}

func provisioningSince(id string, age time.Duration) routingrepo.CustomDomain {
	d := domainIn(id, "PROVISIONING")
	d.ProjectID = "proj-" + id
	verified := verifierNow.Add(-age)
	d.VerifiedAt = &verified
	return d
}

func TestSyncer_failsADomainThatStaysUnreadyPastTheProvisioningTimeout(t *testing.T) {
	// Arrange
	store := newSyncStore(provisioningSince("old", ProvisioningTimeout+time.Minute), provisioningSince("young", ProvisioningTimeout-time.Minute))
	reader := fakeReader{byID: map[string]Realization{
		"old":   {Exists: true, FailureMessage: "order errored: rate limited"},
		"young": {Exists: true},
	}}
	notes := &recordingNotifications{}
	s := newSyncer(store, reader, &countingRealizer{}, nil)
	s.Notifications = notes

	// Act
	err := s.SyncOnce(context.Background())

	// Assert
	require.NoError(t, err)
	require.Equal(t, "FAILED", store.states["old"])
	require.Equal(t, "order errored: rate limited", store.reasons["old"])
	require.NotContains(t, store.states, "young")
	require.Len(t, notes.events, 1)
	require.Equal(t, "custom_domain.failed", notes.events[0].EventType)
	require.Equal(t, "proj-old", notes.events[0].ProjectID)
}

func TestSyncer_failedDomainBecomesActiveWhenTheCertificateIsEventuallyIssued(t *testing.T) {
	// Arrange
	store := newSyncStore(domainIn("a", "FAILED"), domainIn("b", "FAILED"))
	reader := fakeReader{byID: map[string]Realization{"a": {Exists: true, Ready: true}, "b": {Exists: true}}}
	s := newSyncer(store, reader, &countingRealizer{}, nil)

	// Act
	err := s.SyncOnce(context.Background())

	// Assert
	require.NoError(t, err)
	require.Equal(t, "ACTIVE", store.states["a"])
	require.NotContains(t, store.states, "b")
}

func TestSyncer_doesNotNotifyWhenAnotherReplicaAlreadyFailedTheDomain(t *testing.T) {
	// Arrange
	store := newSyncStore(provisioningSince("a", ProvisioningTimeout+time.Hour))
	store.current["a"] = "FAILED"
	notes := &recordingNotifications{}
	s := newSyncer(store, fakeReader{byID: map[string]Realization{"a": {Exists: true}}}, &countingRealizer{}, nil)
	s.Notifications = notes

	// Act
	err := s.SyncOnce(context.Background())

	// Assert
	require.NoError(t, err)
	require.Empty(t, notes.events)
}

func activeDomain(id string) routingrepo.CustomDomain {
	d := domainIn(id, "ACTIVE")
	d.ProjectID = "proj-" + id
	return d
}

func expiringIn(d time.Duration) *time.Time {
	t := verifierNow.Add(d)
	return &t
}

func TestSyncer_noticeWarnsOnceWhenACertificateIsCloseToExpiry(t *testing.T) {
	// Arrange
	store := newSyncStore(activeDomain("soon"), activeDomain("later"), activeDomain("unissued"))
	reader := fakeReader{byID: map[string]Realization{
		"soon":     {Exists: true, Ready: true, NotAfter: expiringIn(ExpiryNoticeWindow - time.Hour)},
		"later":    {Exists: true, Ready: true, NotAfter: expiringIn(ExpiryNoticeWindow + time.Hour)},
		"unissued": {Exists: true},
	}}
	notes := &recordingNotifications{}
	s := newSyncer(store, reader, &countingRealizer{}, nil)
	s.Notifications = notes

	// Act
	require.NoError(t, s.NoticeOnce(context.Background()))
	require.NoError(t, s.NoticeOnce(context.Background()))

	// Assert
	require.Len(t, notes.events, 1, "the second pass finds it already announced")
	require.Equal(t, "custom_domain.certificate_expiring", notes.events[0].EventType)
	require.Equal(t, "proj-soon", notes.events[0].ProjectID)
}

func TestSyncer_noticeRecreatesTheCRDOfAnActiveDomainThatLostIt(t *testing.T) {
	// Arrange: the workload cluster's etcd was restored from a snapshot older than the domain (REL-021)
	store := newSyncStore(activeDomain("a"))
	notes := &recordingNotifications{}
	realizer := &countingRealizer{}
	s := newSyncer(store, fakeReader{byID: map[string]Realization{}}, realizer, nil)
	s.Notifications = notes

	// Act
	err := s.NoticeOnce(context.Background())

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"a"}, realizer.realized, "the missing CRD is written again")
	require.Empty(t, notes.events)
	require.NotContains(t, store.states, "a", "the row stays ACTIVE; the controller re-issues the certificate")
}

type recordingAudit struct{ events []auditlog.Event }

func (r *recordingAudit) Record(_ context.Context, e auditlog.Event) { r.events = append(r.events, e) }

func TestSyncer_recordsAnAuditEventWhenADomainBecomesActive(t *testing.T) {
	// Arrange
	store := newSyncStore(provisioningSince("a", time.Minute), provisioningSince("b", time.Minute))
	reader := fakeReader{byID: map[string]Realization{"a": {Exists: true, Ready: true}, "b": {Exists: true}}}
	audit := &recordingAudit{}
	s := newSyncer(store, reader, &countingRealizer{}, nil)
	s.Audit = audit

	// Act
	err := s.SyncOnce(context.Background())

	// Assert
	require.NoError(t, err)
	require.Len(t, audit.events, 1)
	e := audit.events[0]
	require.Equal(t, "routing.customdomains.activate", e.Action)
	require.Equal(t, "proj-a", e.ProjectID)
	require.Equal(t, "a", e.ResourceID)
	require.Equal(t, auditlog.ActorServiceAccount, e.ActorType)
	require.Equal(t, SystemActorID, e.ActorID)
}

func TestSyncer_doesNotRecordActivationWhenAnotherReplicaAlreadyMovedTheDomain(t *testing.T) {
	// Arrange
	store := newSyncStore(provisioningSince("a", time.Minute))
	store.current["a"] = "ACTIVE"
	reader := fakeReader{byID: map[string]Realization{"a": {Exists: true, Ready: true}}}
	audit := &recordingAudit{}
	s := newSyncer(store, reader, &countingRealizer{}, nil)
	s.Audit = audit

	// Act
	err := s.SyncOnce(context.Background())

	// Assert
	require.NoError(t, err)
	require.Empty(t, audit.events)
}
