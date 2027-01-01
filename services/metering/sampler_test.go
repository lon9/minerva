package metering

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/meteringrepo"
)

const storageSource = "storage"

type fakeSnapshotSource struct {
	snapshot Snapshot
	err      error
}

func (f *fakeSnapshotSource) SupportedMeters(context.Context) (map[string]MeterKind, error) {
	return nil, errors.New("not used by the sampler")
}

func (f *fakeSnapshotSource) Snapshot(context.Context, []string) (Snapshot, error) {
	return f.snapshot, f.err
}

func (f *fakeSnapshotSource) Interval(context.Context, []string, time.Time, time.Time) (IntervalUsage, error) {
	return IntervalUsage{}, errors.New("not used by the sampler")
}

// fakeSampleStore mirrors the repository: a sample is keyed by
// (project, meter, sampled_at) and a repeat is ignored.
type fakeSampleStore struct {
	samples map[sampleKey]meteringrepo.Sample
}

type sampleKey struct {
	project, meter string
	at             time.Time
}

func newFakeSampleStore() *fakeSampleStore {
	return &fakeSampleStore{samples: map[sampleKey]meteringrepo.Sample{}}
}

func (s *fakeSampleStore) Append(_ context.Context, samples []meteringrepo.Sample) error {
	for _, x := range samples {
		k := sampleKey{x.ProjectID, x.Meter, x.SampledAt}
		if _, ok := s.samples[k]; !ok {
			s.samples[k] = x
		}
	}
	return nil
}

func (s *fakeSampleStore) List(_ context.Context, meter string, from, to time.Time) ([]meteringrepo.Sample, error) {
	var out []meteringrepo.Sample
	for _, x := range s.samples {
		if x.Meter == meter && !x.SampledAt.Before(from) && x.SampledAt.Before(to) {
			out = append(out, x)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SampledAt.Before(out[j].SampledAt) })
	return out, nil
}

func (s *fakeSampleStore) DeleteBefore(_ context.Context, cutoff time.Time) (int64, error) {
	var n int64
	for k, x := range s.samples {
		if x.SampledAt.Before(cutoff) {
			delete(s.samples, k)
			n++
		}
	}
	return n, nil
}

type samplerFixture struct {
	source  *fakeSnapshotSource
	samples *fakeSampleStore
	store   *fakeHourlyStore
	runs    *fakeRunStore
	orgs    fakeOrgs
}

func newSamplerFixture() *samplerFixture {
	return &samplerFixture{
		source:  &fakeSnapshotSource{},
		samples: newFakeSampleStore(),
		store:   newFakeHourlyStore(),
		runs:    newFakeRunStore(),
		orgs:    fakeOrgs{orgs: map[string]string{"p1": "org-a", "p2": "org-b"}},
	}
}

func (f *samplerFixture) sampler() *Sampler {
	return NewSampler(SamplerConfig{
		Source:        storageSource,
		Meters:        []SnapshotMeter{{Name: "object_storage", Service: "storage", Unit: "byte-second"}},
		MeasurePeriod: 15 * time.Minute,
		LateWindow:    lateWindow,
	}, f.source, f.samples, f.store, f.runs, f.orgs)
}

// observe makes the source report value for project as measured at t, then samples once.
func (f *samplerFixture) observe(t *testing.T, at time.Time, project string, value float64) {
	t.Helper()
	f.source.snapshot = Snapshot{
		MeasuredAt: at,
		Values:     []SnapshotValue{{ProjectID: project, Meter: "object_storage", Value: value, Unit: "byte"}},
	}
	require.NoError(t, f.sampler().Sample(context.Background()))
}

func TestSample_StoresOneSamplePerMeasurementEvenWhenSampledTwice(t *testing.T) {
	// Arrange
	f := newSamplerFixture()

	// Act: sampling every ~10 min sees the 15-min source's measurement twice.
	f.observe(t, base, "p1", 100)
	f.observe(t, base, "p1", 100)

	// Assert
	require.Len(t, f.samples.samples, 1)
	for _, s := range f.samples.samples {
		require.Equal(t, "org-a", s.OrganizationID)
		require.Equal(t, int64(100), s.Value)
		require.True(t, s.SampledAt.Equal(base), "sampled_at must be the source's measured_at")
	}
}

func TestSample_WritesNothingWhenTheSourceIsUnreachable(t *testing.T) {
	// Arrange
	f := newSamplerFixture()
	f.source.err = errors.New("storage-controller unreachable")

	// Act
	err := f.sampler().Sample(context.Background())

	// Assert
	require.Error(t, err)
	require.Empty(t, f.samples.samples)
}

func TestSample_KeepsTheSampleUnderUnknownOrganizationWhenProjectsCannotBeResolved(t *testing.T) {
	// Arrange: a snapshot cannot be fetched again later, so it is never dropped.
	f := newSamplerFixture()
	f.orgs.err = errors.New("project service unreachable")

	// Act
	f.observe(t, base, "p1", 100)

	// Assert
	require.Len(t, f.samples.samples, 1)
	for _, s := range f.samples.samples {
		require.Equal(t, UnknownOrganization, s.OrganizationID)
	}
}

func fillHour(t *testing.T, f *samplerFixture, hour time.Time, minutes []int, value float64) {
	t.Helper()
	for _, m := range minutes {
		f.observe(t, hour.Add(time.Duration(m)*time.Minute), "p1", value)
	}
}

func TestSync_RollsUpAFullHourAsMeanTimesSeconds(t *testing.T) {
	// Arrange
	f := newSamplerFixture()
	fillHour(t, f, base, []int{0, 15, 30, 45}, 200)
	now := base.Add(time.Hour + 5*time.Minute)

	// Act
	err := f.sampler().Sync(context.Background(), now, 2*time.Hour)

	// Assert
	require.NoError(t, err)
	rows, _ := f.store.ListPeriod(context.Background(), base, []string{"object_storage"})
	require.Len(t, rows, 1)
	require.True(t, rows[0].Complete)
	require.True(t, decimal.NewFromInt(200*3600).Equal(*rows[0].Quantity))
	require.Equal(t, "storage", rows[0].Service)
	require.Equal(t, "byte-second", rows[0].Unit)
	require.Equal(t, "org-a", rows[0].OrganizationID)
	require.Equal(t, meteringrepo.RunOK, f.runs.runs[base].Status)
}

func TestSync_StoresAnHourWithTooFewMeasurementsAsNullAndIncomplete(t *testing.T) {
	// Arrange: 1 of the 4 expected 15-minute measurements.
	f := newSamplerFixture()
	fillHour(t, f, base, []int{0}, 200)
	now := base.Add(time.Hour + 5*time.Minute)

	// Act
	err := f.sampler().Sync(context.Background(), now, 2*time.Hour)

	// Assert: still retryable inside the window, but never a mean of the survivors.
	require.NoError(t, err)
	rows, _ := f.store.ListPeriod(context.Background(), base, []string{"object_storage"})
	require.Len(t, rows, 1)
	require.False(t, rows[0].Complete)
	require.Nil(t, rows[0].Quantity)
	require.Equal(t, meteringrepo.RunFailed, f.runs.runs[base].Status)
}

func TestSync_ClosesAnIncompleteHourAsAGapOncePastTheWindow(t *testing.T) {
	// Arrange
	f := newSamplerFixture()
	fillHour(t, f, base, []int{0}, 200)
	now := base.Add(time.Hour + lateWindow + time.Minute)

	// Act
	require.NoError(t, f.sampler().Sync(context.Background(), now, 6*time.Hour))

	// Assert
	rows, _ := f.store.ListPeriod(context.Background(), base, []string{"object_storage"})
	require.Len(t, rows, 1)
	require.False(t, rows[0].Complete)
	require.NotNil(t, rows[0].ClosedAt)
	require.Equal(t, meteringrepo.RunGap, f.runs.runs[base].Status)
}

func TestSync_TreatsAnHourWithoutAnySampleAsAGapNotAsZero(t *testing.T) {
	// Arrange: p1 was measured last hour, then the sampler was down all of this hour.
	f := newSamplerFixture()
	prev := base.Add(-time.Hour)
	fillHour(t, f, prev, []int{0, 15, 30, 45}, 200)
	now := base.Add(time.Hour + lateWindow + time.Minute)

	// Act
	require.NoError(t, f.sampler().Sync(context.Background(), now, 6*time.Hour))

	// Assert
	rows, _ := f.store.ListPeriod(context.Background(), base, []string{"object_storage"})
	require.Len(t, rows, 1)
	require.Equal(t, "p1", rows[0].ProjectID)
	require.False(t, rows[0].Complete)
	require.Nil(t, rows[0].Quantity)
	require.Equal(t, meteringrepo.RunGap, f.runs.runs[base].Status)
}

func TestSync_MarksAnHourIncompleteWhenTheOrganizationIsUnknown(t *testing.T) {
	// Arrange
	f := newSamplerFixture()
	f.orgs.err = errors.New("project service unreachable")
	fillHour(t, f, base, []int{0, 15, 30, 45}, 200)
	f.orgs.err = nil
	now := base.Add(time.Hour + 5*time.Minute)

	// Act
	require.NoError(t, f.sampler().Sync(context.Background(), now, 2*time.Hour))

	// Assert
	rows, _ := f.store.ListPeriod(context.Background(), base, []string{"object_storage"})
	require.Len(t, rows, 1)
	require.Equal(t, UnknownOrganization, rows[0].OrganizationID)
	require.False(t, rows[0].Complete)
}

func TestSync_DropsSamplesOlderThanTheRetention(t *testing.T) {
	// Arrange
	f := newSamplerFixture()
	old := base.Add(-4 * 24 * time.Hour)
	f.observe(t, old, "p1", 1)
	f.observe(t, base, "p1", 2)
	now := base.Add(time.Hour + 5*time.Minute)

	// Act
	require.NoError(t, f.sampler().Sync(context.Background(), now, time.Hour))

	// Assert
	require.Len(t, f.samples.samples, 1)
}

// observeAll makes the source report one value per project, all measured at the
// same time, then samples once.
func (f *samplerFixture) observeAll(t *testing.T, at time.Time, value float64, projects ...string) {
	t.Helper()
	values := make([]SnapshotValue, 0, len(projects))
	for _, p := range projects {
		values = append(values, SnapshotValue{ProjectID: p, Meter: "object_storage", Value: value, Unit: "byte"})
	}
	f.source.snapshot = Snapshot{MeasuredAt: at, Values: values}
	require.NoError(t, f.sampler().Sample(context.Background()))
}

func TestSync_DoesNotFailTheRunForAProjectCreatedMidHour(t *testing.T) {
	// Arrange: p1 is measured all hour; p2 only appears at minute 45.
	f := newSamplerFixture()
	for _, m := range []int{0, 15, 30} {
		f.observeAll(t, base.Add(time.Duration(m)*time.Minute), 200, "p1")
	}
	f.observeAll(t, base.Add(45*time.Minute), 200, "p1", "p2")
	now := base.Add(time.Hour + 5*time.Minute)

	// Act
	err := f.sampler().Sync(context.Background(), now, 2*time.Hour)

	// Assert: p2's hour is stored incomplete, but the source did not fail.
	require.NoError(t, err)
	rows, _ := f.store.ListPeriod(context.Background(), base, []string{"object_storage"})
	require.Len(t, rows, 2)
	for _, r := range rows {
		if r.ProjectID == "p2" {
			require.False(t, r.Complete)
			require.Nil(t, r.Quantity)
		} else {
			require.True(t, r.Complete)
		}
	}
	require.Equal(t, meteringrepo.RunOK, f.runs.runs[base].Status)
}

func TestSync_DoesNotFailTheRunForAProjectDeletedMidHour(t *testing.T) {
	// Arrange: p2 is measured once at minute 0, then deleted.
	f := newSamplerFixture()
	f.observeAll(t, base, 200, "p1", "p2")
	for _, m := range []int{15, 30, 45} {
		f.observeAll(t, base.Add(time.Duration(m)*time.Minute), 200, "p1")
	}
	now := base.Add(time.Hour + 5*time.Minute)

	// Act
	err := f.sampler().Sync(context.Background(), now, 2*time.Hour)

	// Assert
	require.NoError(t, err)
	require.Equal(t, meteringrepo.RunOK, f.runs.runs[base].Status)
}

func TestSync_StillFailsTheRunWhenTheSourceItselfMissedTheHour(t *testing.T) {
	// Arrange: every project has only one measurement, so the source was down.
	f := newSamplerFixture()
	f.observeAll(t, base, 200, "p1", "p2")
	now := base.Add(time.Hour + 5*time.Minute)

	// Act
	require.NoError(t, f.sampler().Sync(context.Background(), now, 2*time.Hour))

	// Assert
	require.Equal(t, meteringrepo.RunFailed, f.runs.runs[base].Status)
}
