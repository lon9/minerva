package metering

import (
	"bytes"
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func newWarner(buf *bytes.Buffer) *RetentionWarner {
	return NewRetentionWarner(0, slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
}

func TestRetentionWarner_WarnsAboutClustersBelowThreeDaysOnly(t *testing.T) {
	// Arrange
	var buf bytes.Buffer
	w := newWarner(&buf)

	// Act
	short := w.Observe(context.Background(), "workloadobs", map[string]time.Duration{
		"dev":  2 * time.Hour,
		"edge": 72*time.Hour - time.Second,
		"ok":   72 * time.Hour,
		"prod": 15 * 24 * time.Hour,
	})

	// Assert
	require.Equal(t, []string{"dev", "edge"}, short)
	require.Contains(t, buf.String(), "level=WARN")
	require.Contains(t, buf.String(), "cluster=dev")
	require.NotContains(t, buf.String(), "cluster=prod")
}

func TestRetentionWarner_SaysNothingWhenEveryClusterKeepsEnough(t *testing.T) {
	// Arrange
	var buf bytes.Buffer

	// Act
	short := newWarner(&buf).Observe(context.Background(), "workloadobs", map[string]time.Duration{"prod": 15 * 24 * time.Hour})

	// Assert
	require.Empty(t, short)
	require.Empty(t, buf.String())
}

func TestCollectHour_ReportsTheSourcesClusterRetentionsToTheObserver(t *testing.T) {
	// Arrange
	f := newFixture()
	f.source.byHour[base] = IntervalUsage{Retentions: map[string]time.Duration{"c1": 2 * time.Hour}}
	var buf bytes.Buffer
	c := NewCollector(CollectorConfig{Source: testSource, Meters: testMeters, LateWindow: lateWindow, Retention: newWarner(&buf)},
		f.source, f.store, f.runs, f.orgs)

	// Act
	err := c.CollectHour(context.Background(), base, base.Add(time.Hour+time.Minute))

	// Assert
	require.NoError(t, err)
	require.Contains(t, buf.String(), "cluster=c1")
	require.Contains(t, buf.String(), "source=workloadobs")
}
