package meteringrepo_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/metering/dbtest"
	"github.com/lon9/minerva/db/meteringrepo"
)

func sample(project string, at time.Time, value int64) meteringrepo.Sample {
	return meteringrepo.Sample{ProjectID: project, Meter: "object_storage", SampledAt: at, OrganizationID: "org-1", Value: value}
}

func TestSampleRepository_AppendIsIdempotentOnTheSameKey(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := meteringrepo.NewSampleRepository(dbtest.NewPostgres(t))
	s := sample("proj-1", hour0, 100)

	// Act
	require.NoError(t, r.Append(ctx, []meteringrepo.Sample{s}))
	require.NoError(t, r.Append(ctx, []meteringrepo.Sample{s}))
	got, err := r.List(ctx, "object_storage", hour0, hour0.Add(time.Hour))

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 1)
}

func TestSampleRepository_ListIsHalfOpenAndOrderedBySampledAt(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := meteringrepo.NewSampleRepository(dbtest.NewPostgres(t))
	require.NoError(t, r.Append(ctx, []meteringrepo.Sample{
		sample("proj-1", hour0.Add(10*time.Minute), 2),
		sample("proj-1", hour0, 1),
		sample("proj-1", hour0.Add(time.Hour), 3),
	}))

	// Act
	got, err := r.List(ctx, "object_storage", hour0, hour0.Add(time.Hour))

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 2, "the end of the window is exclusive")
	require.Equal(t, int64(1), got[0].Value)
	require.Equal(t, int64(2), got[1].Value)
}

func TestSampleRepository_DeleteBeforeRemovesOnlyOlderSamples(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := meteringrepo.NewSampleRepository(dbtest.NewPostgres(t))
	require.NoError(t, r.Append(ctx, []meteringrepo.Sample{
		sample("proj-1", hour0.Add(-72*time.Hour), 1),
		sample("proj-1", hour0, 2),
	}))

	// Act
	n, err := r.DeleteBefore(ctx, hour0.Add(-time.Hour))
	got, listErr := r.List(ctx, "object_storage", hour0.Add(-100*time.Hour), hour0.Add(time.Hour))

	// Assert
	require.NoError(t, err)
	require.NoError(t, listErr)
	require.Equal(t, int64(1), n)
	require.Len(t, got, 1)
}
