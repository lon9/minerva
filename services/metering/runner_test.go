package metering_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/metering"
)

// stepLog records the order the runner calls its parts in.
type stepLog struct{ steps []string }

type fakeStep struct {
	name    string
	log     *stepLog
	err     error
	horizon time.Duration
	now     time.Time
}

func (f *fakeStep) Sync(_ context.Context, now time.Time, horizon time.Duration) error {
	f.log.steps = append(f.log.steps, f.name+".sync")
	f.horizon, f.now = horizon, now
	return f.err
}

func (f *fakeStep) Sample(context.Context) error {
	f.log.steps = append(f.log.steps, f.name+".sample")
	return f.err
}

func (f *fakeStep) Maintain(_ context.Context, now time.Time) error {
	f.log.steps = append(f.log.steps, f.name+".maintain")
	f.now = now
	return f.err
}

var tickNow = time.Date(2026, 10, 22, 12, 5, 0, 0, time.UTC)

func newRunner(log *stepLog, horizon time.Duration, collectors []*fakeStep, samplers []*fakeStep, rollup, partitions *fakeStep) *metering.Runner {
	r := metering.NewRunner(metering.RunnerConfig{Horizon: horizon, Now: func() time.Time { return tickNow }})
	for _, c := range collectors {
		r.AddCollector(c)
	}
	for _, s := range samplers {
		r.AddSampler(s)
	}
	r.SetRollup(rollup)
	r.SetPartitions(partitions)
	return r
}

func TestRunner_Tick_RunsPartitionsThenSamplesThenSyncsThenRollsUp(t *testing.T) {
	// Arrange
	log := &stepLog{}
	collector := &fakeStep{name: "workloadobs", log: log}
	sampler := &fakeStep{name: "storage", log: log}
	rollup := &fakeStep{name: "rollup", log: log}
	partitions := &fakeStep{name: "partitions", log: log}
	r := newRunner(log, 72*time.Hour, []*fakeStep{collector}, []*fakeStep{sampler}, rollup, partitions)

	// Act
	err := r.Tick(context.Background())

	// Assert: samples are taken before any hour is folded, and the daily rollup runs last so
	// the hours it sums are already closed.
	require.NoError(t, err)
	require.Equal(t, []string{
		"partitions.maintain", "storage.sample", "workloadobs.sync", "storage.sync", "rollup.sync",
	}, log.steps)
	require.Equal(t, 72*time.Hour, collector.horizon)
	require.Equal(t, tickNow, collector.now)
	require.Equal(t, tickNow, partitions.now)
}

func TestRunner_Tick_OneFailingPartDoesNotStopTheOthers(t *testing.T) {
	// Arrange
	log := &stepLog{}
	boom := errors.New("workloadobs down")
	collectors := []*fakeStep{{name: "workloadobs", log: log, err: boom}, {name: "build", log: log}}
	sampler := &fakeStep{name: "storage", log: log}
	rollup := &fakeStep{name: "rollup", log: log}
	partitions := &fakeStep{name: "partitions", log: log}
	r := newRunner(log, time.Hour, collectors, []*fakeStep{sampler}, rollup, partitions)

	// Act
	err := r.Tick(context.Background())

	// Assert
	require.ErrorIs(t, err, boom, "the failure is reported so the leader loop logs it")
	require.Contains(t, log.steps, "build.sync")
	require.Contains(t, log.steps, "storage.sync")
	require.Contains(t, log.steps, "rollup.sync")
}

func TestRunner_Tick_StopsBetweenPartsWhenTheContextIsDone(t *testing.T) {
	// Arrange
	log := &stepLog{}
	r := newRunner(log, time.Hour, []*fakeStep{{name: "a", log: log}}, nil, &fakeStep{name: "rollup", log: log}, &fakeStep{name: "partitions", log: log})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Act
	err := r.Tick(ctx)

	// Assert
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, log.steps)
}
