package database_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/database"
	"github.com/lon9/minerva/services/workloadobs"
)

// fakeQuerier answers each query with the first value whose key the query contains.
type fakeQuerier struct {
	answers map[string]float64
	err     error

	clusters []string
	queries  []string
}

func (f *fakeQuerier) QueryInstant(_ context.Context, clusterID, promQL string) (workloadobs.MetricPoint, bool, error) {
	f.clusters = append(f.clusters, clusterID)
	f.queries = append(f.queries, promQL)
	if f.err != nil {
		return workloadobs.MetricPoint{}, false, f.err
	}
	for key, v := range f.answers {
		if strings.Contains(promQL, key) {
			return workloadobs.MetricPoint{Time: backupNow, Value: v}, true, nil
		}
	}
	return workloadobs.MetricPoint{}, false, nil
}

func TestPrometheusUsage_readsSizeAndConnectionsOfTheDatabasesPrimary(t *testing.T) {
	// Arrange
	q := &fakeQuerier{answers: map[string]float64{"cnpg_pg_database_size_bytes": 1.5e9, "cnpg_backends_total": 12}}

	// Act
	got, err := database.NewPrometheusUsage(q).DatabaseUsage(context.Background(), "cluster-a", testNS, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Equal(t, &database.UsageSample{StorageUsedBytes: 1500000000, Connections: 12, SampleTime: backupNow}, got)
	require.Len(t, q.queries, 2)
	for _, query := range q.queries {
		require.Contains(t, query, fmt.Sprintf("namespace=%q", testNS))
		require.Contains(t, query, fmt.Sprintf("database_id=%q", dbID(1)))
		require.Contains(t, query, `role="primary"`)
	}
	require.Equal(t, []string{"cluster-a", "cluster-a"}, q.clusters)
}

func TestPrometheusUsage_hasNoSampleWhenNothingWasScraped(t *testing.T) {
	// Arrange
	q := &fakeQuerier{}

	// Act
	got, err := database.NewPrometheusUsage(q).DatabaseUsage(context.Background(), "c", testNS, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Nil(t, got)
}

func TestPrometheusUsage_aBackendFailureIsUnavailableAndHidesTheCause(t *testing.T) {
	// Arrange
	q := &fakeQuerier{err: fmt.Errorf("%w: prometheus down at 10.0.0.1", workloadobs.ErrBackendUnavailable)}

	// Act
	_, err := database.NewPrometheusUsage(q).DatabaseUsage(context.Background(), "c", testNS, dbID(1))

	// Assert
	require.ErrorIs(t, err, database.ErrUsageUnavailable)
	require.NotContains(t, err.Error(), "10.0.0.1")
}

func TestPrometheusUsage_refusesIdentifiersThatCouldWidenTheQuery(t *testing.T) {
	for _, tc := range []struct{ name, namespace, id string }{
		{"quote in namespace", `env-x"}`, dbID(1)},
		{"matcher in id", testNS, `db-1",role=~".*`},
		{"empty id", testNS, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			q := &fakeQuerier{}

			// Act
			_, err := database.NewPrometheusUsage(q).DatabaseUsage(context.Background(), "c", tc.namespace, tc.id)

			// Assert
			require.Error(t, err)
			require.Empty(t, q.queries)
		})
	}
}

func TestPrometheusUsage_stampsTheOlderOfTheTwoSamples(t *testing.T) {
	// Arrange
	older, newer := backupNow.Add(-30*time.Second), backupNow
	q := &timedQuerier{times: map[string]time.Time{"cnpg_pg_database_size_bytes": older, "cnpg_backends_total": newer}}

	// Act
	got, err := database.NewPrometheusUsage(q).DatabaseUsage(context.Background(), "c", testNS, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Equal(t, older, got.SampleTime)
}

type timedQuerier struct{ times map[string]time.Time }

func (f *timedQuerier) QueryInstant(_ context.Context, _, promQL string) (workloadobs.MetricPoint, bool, error) {
	for key, at := range f.times {
		if strings.Contains(promQL, key) {
			return workloadobs.MetricPoint{Time: at, Value: 1}, true, nil
		}
	}
	return workloadobs.MetricPoint{}, false, nil
}
