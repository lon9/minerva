package audit

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/db/auditrepo"
)

// pruneNow is mid-October 2026. A 90d partition of June 2026 expired on
// 2026-09-28 (month end 2026-07-01 + 90 days); one of July 2026 expires on
// 2026-10-29.
var pruneNow = time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)

var (
	expiredJune = auditchrepo.Partition{RetentionClass: "90d", Month: 202606}
	liveJuly    = auditchrepo.Partition{RetentionClass: "90d", Month: 202607}
)

type fakePartitionStore struct {
	partitions []auditchrepo.Partition
	extents    map[auditchrepo.Partition][]auditchrepo.ProjectExtent
	listErr    error
	extentErr  error
	dropErr    map[auditchrepo.Partition]error
	dropped    []auditchrepo.Partition
}

func (s *fakePartitionStore) Partitions(context.Context) ([]auditchrepo.Partition, error) {
	return s.partitions, s.listErr
}

func (s *fakePartitionStore) ProjectExtents(_ context.Context, p auditchrepo.Partition) ([]auditchrepo.ProjectExtent, error) {
	return s.extents[p], s.extentErr
}

func (s *fakePartitionStore) DropPartition(_ context.Context, p auditchrepo.Partition) error {
	if err := s.dropErr[p]; err != nil {
		return err
	}
	s.dropped = append(s.dropped, p)
	return nil
}

type fakePrunePolicies struct {
	policies map[string]auditrepo.RetentionPolicy
	err      error
}

func (f fakePrunePolicies) Get(_ context.Context, projectID string) (auditrepo.RetentionPolicy, error) {
	if f.err != nil {
		return auditrepo.RetentionPolicy{}, f.err
	}
	if p, ok := f.policies[projectID]; ok {
		return p, nil
	}
	return auditrepo.RetentionPolicy{ProjectID: projectID, RetentionClass: "90d"}, nil
}

type fakePruneRuns map[string]auditrepo.SucceededRun

func (f fakePruneRuns) LatestSucceeded(_ context.Context, projectID string) (auditrepo.SucceededRun, bool, error) {
	r, ok := f[projectID]
	return r, ok, nil
}

func archiving(projectID string) auditrepo.RetentionPolicy {
	return auditrepo.RetentionPolicy{ProjectID: projectID, RetentionClass: "90d", ArchiveEnabled: true, ArchiveBucket: "b"}
}

func extentOf(projectID string, recorded time.Time) auditchrepo.ProjectExtent {
	return auditchrepo.ProjectExtent{ProjectID: projectID, MaxRecordedAt: recorded}
}

func newTestPruner(store *fakePartitionStore, policies fakePrunePolicies, runs fakePruneRuns) *Pruner {
	return NewPruner(store, policies, runs, PrunerConfig{Now: func() time.Time { return pruneNow }})
}

func TestPruner_DropsAnExpiredPartitionWhenNoProjectArchives(t *testing.T) {
	// Arrange: archive-disabled projects are excluded from the watermark condition (4.3節).
	store := &fakePartitionStore{
		partitions: []auditchrepo.Partition{expiredJune},
		extents:    map[auditchrepo.Partition][]auditchrepo.ProjectExtent{expiredJune: {extentOf("quiet", pruneNow)}},
	}

	// Act
	res, err := newTestPruner(store, fakePrunePolicies{}, fakePruneRuns{}).Prune(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if len(store.dropped) != 1 || store.dropped[0] != expiredJune || len(res.Dropped) != 1 || len(res.Held) != 0 {
		t.Fatalf("dropped = %v, result = %+v, want the expired partition dropped and nothing held", store.dropped, res)
	}
}

func TestPruner_KeepsAPartitionThatHasNotExpired(t *testing.T) {
	// Arrange
	store := &fakePartitionStore{partitions: []auditchrepo.Partition{liveJuly}}

	// Act
	res, err := newTestPruner(store, fakePrunePolicies{}, fakePruneRuns{}).Prune(context.Background())

	// Assert
	if err != nil || len(store.dropped) != 0 {
		t.Fatalf("err = %v, dropped = %v, want an unexpired partition left alone", err, store.dropped)
	}
	if res.NotExpired != 1 {
		t.Fatalf("NotExpired = %d, want 1", res.NotExpired)
	}
}

func TestPruner_ExpiryIsMonthEndPlusTheClassRetentionInclusive(t *testing.T) {
	tests := []struct {
		name      string
		partition auditchrepo.Partition
		now       time.Time
		dropped   bool
	}{
		{"90d one second before", auditchrepo.Partition{RetentionClass: "90d", Month: 202606}, time.Date(2026, 9, 28, 23, 59, 59, 0, time.UTC), false},
		{"90d at the instant", auditchrepo.Partition{RetentionClass: "90d", Month: 202606}, time.Date(2026, 9, 29, 0, 0, 0, 0, time.UTC), true},
		{"30d one second before", auditchrepo.Partition{RetentionClass: "30d", Month: 202609}, time.Date(2026, 10, 30, 23, 59, 59, 0, time.UTC), false},
		{"30d at the instant", auditchrepo.Partition{RetentionClass: "30d", Month: 202609}, time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC), true},
		{"365d one second before", auditchrepo.Partition{RetentionClass: "365d", Month: 202509}, time.Date(2026, 9, 30, 23, 59, 59, 0, time.UTC), false},
		{"365d at the instant", auditchrepo.Partition{RetentionClass: "365d", Month: 202509}, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), true},
		{"a December month rolls into January", auditchrepo.Partition{RetentionClass: "30d", Month: 202512}, time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			store := &fakePartitionStore{partitions: []auditchrepo.Partition{tt.partition}}
			p := NewPruner(store, fakePrunePolicies{}, fakePruneRuns{}, PrunerConfig{Now: func() time.Time { return tt.now }})

			// Act
			_, err := p.Prune(context.Background())

			// Assert
			if err != nil {
				t.Fatalf("Prune: %v", err)
			}
			if got := len(store.dropped) == 1; got != tt.dropped {
				t.Fatalf("dropped = %v, want dropped=%v", store.dropped, tt.dropped)
			}
		})
	}
}

func TestPruner_HoldsUntilEveryArchivingProjectsWatermarkPassesItsNewestRow(t *testing.T) {
	tests := []struct {
		name      string
		watermark time.Time
		hasRun    bool
		dropped   bool
	}{
		{"watermark past the newest row", pruneNow.Add(-time.Hour), true, true},
		{"watermark equal to the newest row", pruneNow.Add(-2 * time.Hour), true, false},
		{"watermark before the newest row", pruneNow.Add(-3 * time.Hour), true, false},
		{"archive enabled but never succeeded", time.Time{}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange: the project's newest row in the partition was recorded 2h ago.
			store := &fakePartitionStore{
				partitions: []auditchrepo.Partition{expiredJune},
				extents:    map[auditchrepo.Partition][]auditchrepo.ProjectExtent{expiredJune: {extentOf("p1", pruneNow.Add(-2*time.Hour))}},
			}
			runs := fakePruneRuns{}
			if tt.hasRun {
				runs["p1"] = auditrepo.SucceededRun{Watermark: tt.watermark, Bucket: "b", ManifestSHA256: "h"}
			}
			policies := fakePrunePolicies{policies: map[string]auditrepo.RetentionPolicy{"p1": archiving("p1")}}

			// Act
			res, err := newTestPruner(store, policies, runs).Prune(context.Background())

			// Assert
			if err != nil {
				t.Fatalf("Prune: %v", err)
			}
			if got := len(store.dropped) == 1; got != tt.dropped {
				t.Fatalf("dropped = %v, want dropped=%v", store.dropped, tt.dropped)
			}
			if !tt.dropped && (len(res.Held) != 1 || res.Held[0].ProjectID != "p1" || res.Held[0].Partition != expiredJune || res.Held[0].Reason == "") {
				t.Fatalf("held = %+v, want the partition held because of p1 with a reason", res.Held)
			}
		})
	}
}

func TestPruner_AHeldPartitionReportsHowStaleTheProjectsWatermarkIs(t *testing.T) {
	tests := []struct {
		name    string
		hasRun  bool
		wantLag time.Duration
	}{
		{"watermark 5h behind now", true, 5 * time.Hour},
		{"no run has succeeded yet", false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange: the newest row is 2h old, so a watermark 5h behind now is held back.
			store := &fakePartitionStore{
				partitions: []auditchrepo.Partition{expiredJune},
				extents:    map[auditchrepo.Partition][]auditchrepo.ProjectExtent{expiredJune: {extentOf("p1", pruneNow.Add(-2*time.Hour))}},
			}
			runs := fakePruneRuns{}
			if tt.hasRun {
				runs["p1"] = auditrepo.SucceededRun{Watermark: pruneNow.Add(-5 * time.Hour), Bucket: "b", ManifestSHA256: "h"}
			}
			policies := fakePrunePolicies{policies: map[string]auditrepo.RetentionPolicy{"p1": archiving("p1")}}

			// Act
			res, err := newTestPruner(store, policies, runs).Prune(context.Background())

			// Assert
			if err != nil {
				t.Fatalf("Prune: %v", err)
			}
			if len(res.Held) != 1 {
				t.Fatalf("held = %+v, want one", res.Held)
			}
			if got := res.Held[0].WatermarkLag; got != tt.wantLag {
				t.Fatalf("WatermarkLag = %v, want %v", got, tt.wantLag)
			}
		})
	}
}

func TestPruner_OneStalledProjectHoldsOnlyThePartitionsItHasDataIn(t *testing.T) {
	// Arrange: p-stalled has data only in June; the May partition has an unrelated project.
	may := auditchrepo.Partition{RetentionClass: "90d", Month: 202605}
	store := &fakePartitionStore{
		partitions: []auditchrepo.Partition{may, expiredJune},
		extents: map[auditchrepo.Partition][]auditchrepo.ProjectExtent{
			may:         {extentOf("p-other", pruneNow.Add(-24*time.Hour))},
			expiredJune: {extentOf("p-stalled", pruneNow.Add(-2*time.Hour)), extentOf("p-other", pruneNow.Add(-2*time.Hour))},
		},
	}
	policies := fakePrunePolicies{policies: map[string]auditrepo.RetentionPolicy{"p-stalled": archiving("p-stalled")}}
	runs := fakePruneRuns{"p-stalled": {Watermark: pruneNow.Add(-5 * time.Hour), Bucket: "b", ManifestSHA256: "h"}}

	// Act
	res, err := newTestPruner(store, policies, runs).Prune(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if len(store.dropped) != 1 || store.dropped[0] != may {
		t.Fatalf("dropped = %v, want only the May partition", store.dropped)
	}
	if len(res.Held) != 1 || res.Held[0].Partition != expiredJune || res.Held[0].ProjectID != "p-stalled" {
		t.Fatalf("held = %+v, want June held by p-stalled", res.Held)
	}
}

func TestPruner_AnArchiveDisabledProjectNeverBlocksADrop(t *testing.T) {
	// Arrange: the project archived once and has since turned archive off, with an old watermark.
	store := &fakePartitionStore{
		partitions: []auditchrepo.Partition{expiredJune},
		extents:    map[auditchrepo.Partition][]auditchrepo.ProjectExtent{expiredJune: {extentOf("p-off", pruneNow)}},
	}
	runs := fakePruneRuns{"p-off": {Watermark: pruneNow.Add(-72 * time.Hour), Bucket: "b", ManifestSHA256: "h"}}

	// Act
	_, err := newTestPruner(store, fakePrunePolicies{}, runs).Prune(context.Background())

	// Assert
	if err != nil || len(store.dropped) != 1 {
		t.Fatalf("err = %v, dropped = %v, want the partition dropped: disabled projects are excluded (4.3節)", err, store.dropped)
	}
}

func TestPruner_NeverDropsAnUnknownRetentionClass(t *testing.T) {
	// Arrange
	odd := auditchrepo.Partition{RetentionClass: "7y", Month: 201001}
	store := &fakePartitionStore{partitions: []auditchrepo.Partition{odd}}

	// Act
	res, err := newTestPruner(store, fakePrunePolicies{}, fakePruneRuns{}).Prune(context.Background())

	// Assert
	if err != nil || len(store.dropped) != 0 {
		t.Fatalf("err = %v, dropped = %v, want an unrecognised class left alone", err, store.dropped)
	}
	if len(res.Held) != 1 || !strings.Contains(res.Held[0].Reason, "retention class") {
		t.Fatalf("held = %+v, want the unknown class reported", res.Held)
	}
}

func TestPruner_APolicyReadFailureHoldsThePartitionAndFailsTheRun(t *testing.T) {
	// Arrange
	store := &fakePartitionStore{
		partitions: []auditchrepo.Partition{expiredJune},
		extents:    map[auditchrepo.Partition][]auditchrepo.ProjectExtent{expiredJune: {extentOf("p1", pruneNow)}},
	}

	// Act
	_, err := newTestPruner(store, fakePrunePolicies{err: errors.New("postgres down")}, fakePruneRuns{}).Prune(context.Background())

	// Assert
	if err == nil || !strings.Contains(err.Error(), "postgres down") {
		t.Fatalf("err = %v, want the policy read failure", err)
	}
	if len(store.dropped) != 0 {
		t.Fatalf("dropped = %v, want nothing dropped when archive state is unknown", store.dropped)
	}
}

func TestPruner_AnExtentReadFailureHoldsThatPartitionOnly(t *testing.T) {
	// Arrange
	store := &fakePartitionStore{partitions: []auditchrepo.Partition{expiredJune}, extentErr: errors.New("clickhouse timeout")}

	// Act
	_, err := newTestPruner(store, fakePrunePolicies{}, fakePruneRuns{}).Prune(context.Background())

	// Assert
	if err == nil || len(store.dropped) != 0 {
		t.Fatalf("err = %v, dropped = %v, want an error and no drop when the newest rows cannot be read", err, store.dropped)
	}
}

func TestPruner_ADropFailureIsReportedAndTheRestStillRun(t *testing.T) {
	// Arrange
	may := auditchrepo.Partition{RetentionClass: "90d", Month: 202605}
	store := &fakePartitionStore{
		partitions: []auditchrepo.Partition{may, expiredJune},
		dropErr:    map[auditchrepo.Partition]error{may: errors.New("keeper unavailable")},
	}

	// Act
	res, err := newTestPruner(store, fakePrunePolicies{}, fakePruneRuns{}).Prune(context.Background())

	// Assert
	if err == nil || !strings.Contains(err.Error(), "keeper unavailable") {
		t.Fatalf("err = %v, want the drop failure", err)
	}
	if len(store.dropped) != 1 || store.dropped[0] != expiredJune || len(res.Dropped) != 1 {
		t.Fatalf("dropped = %v, want June still dropped after May failed", store.dropped)
	}
}

func TestPruner_APartitionListingFailureIsReturned(t *testing.T) {
	// Arrange
	store := &fakePartitionStore{listErr: errors.New("system.parts unreadable")}

	// Act
	_, err := newTestPruner(store, fakePrunePolicies{}, fakePruneRuns{}).Prune(context.Background())

	// Assert
	if err == nil {
		t.Fatal("Prune succeeded without being able to list partitions")
	}
}
