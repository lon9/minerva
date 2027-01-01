package workloadobs

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var testNow = time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)

func TestLimits_defaultsMatchTheDesign(t *testing.T) {
	// Act
	l := DefaultLimits()

	// Assert
	require.Equal(t, 1000, l.LogMaxLines)
	require.Equal(t, 24*time.Hour, l.LogMaxRange)
	require.Equal(t, 10*time.Second, l.QueryTimeout)
	require.Equal(t, 15*time.Minute, l.FollowMaxDuration)
	require.Equal(t, 5, l.FollowPerProject)
	require.Equal(t, 7*24*time.Hour, l.MetricsMaxRange)
	require.Equal(t, 15*time.Second, l.MetricsMinStep)
}

func TestLogRange_defaultsToTheLastDefaultRangeEndingNow(t *testing.T) {
	// Act
	start, end, err := DefaultLimits().logRange(nil, nil, testNow)

	// Assert
	require.NoError(t, err)
	require.Equal(t, testNow, end)
	require.Equal(t, testNow.Add(-time.Hour), start)
}

func TestLogRange_rejectsARangeWiderThanTheMaximum(t *testing.T) {
	// Arrange
	start := testNow.Add(-25 * time.Hour)

	// Act
	_, _, err := DefaultLimits().logRange(timestamppb.New(start), timestamppb.New(testNow), testNow)

	// Assert
	require.ErrorIs(t, err, ErrInvalidArgument)
}

func TestLogRange_rejectsEndNotAfterStart(t *testing.T) {
	// Act
	_, _, err := DefaultLimits().logRange(timestamppb.New(testNow), timestamppb.New(testNow.Add(-time.Minute)), testNow)

	// Assert
	require.ErrorIs(t, err, ErrInvalidArgument)
}

func TestLogRange_startAloneEndsNow(t *testing.T) {
	// Act
	start, end, err := DefaultLimits().logRange(timestamppb.New(testNow.Add(-2*time.Hour)), nil, testNow)

	// Assert
	require.NoError(t, err)
	require.Equal(t, testNow, end)
	require.Equal(t, testNow.Add(-2*time.Hour), start)
}

func TestLogLimit_defaultsAndClamps(t *testing.T) {
	l := DefaultLimits()
	require.Equal(t, l.LogDefaultLines, l.logLimit(0))
	require.Equal(t, 50, l.logLimit(50))
	require.Equal(t, l.LogMaxLines, l.logLimit(1_000_000))
}

func TestLogLimit_treatsNegativeAsUnset(t *testing.T) {
	require.Equal(t, DefaultLimits().LogDefaultLines, DefaultLimits().logLimit(-5))
}

func TestMetricsRange_validatesWidthAndStep(t *testing.T) {
	l := DefaultLimits()
	cases := map[string]struct {
		start, end time.Time
		step       int32
		wantErr    bool
		wantStep   time.Duration
	}{
		"explicit step":         {testNow.Add(-time.Hour), testNow, 60, false, time.Minute},
		"step below minimum":    {testNow.Add(-time.Hour), testNow, 5, true, 0},
		"negative step":         {testNow.Add(-time.Hour), testNow, -1, true, 0},
		"range too wide":        {testNow.Add(-8 * 24 * time.Hour), testNow, 3600, true, 0},
		"end before start":      {testNow, testNow.Add(-time.Hour), 60, true, 0},
		"zero-width range":      {testNow, testNow, 60, true, 0},
		"auto step for an hour": {testNow.Add(-time.Hour), testNow, 0, false, 15 * time.Second},
		"auto step for 7 days":  {testNow.Add(-7 * 24 * time.Hour), testNow, 0, false, 7 * 24 * time.Hour / maxMetricPoints},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			step, err := l.metricsStep(tc.start, tc.end, tc.step)

			// Assert
			if tc.wantErr {
				require.ErrorIs(t, err, ErrInvalidArgument)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantStep, step)
		})
	}
}

func TestMetricsStep_capsPointsPerSeries(t *testing.T) {
	// Act: a 7-day range at the 15s minimum would be 40,320 points.
	_, err := DefaultLimits().metricsStep(testNow.Add(-7*24*time.Hour), testNow, 15)

	// Assert
	require.ErrorIs(t, err, ErrInvalidArgument)
}

func TestLogRange_rejectsTimesFarOutsideTheRetentionWindow(t *testing.T) {
	// Arrange
	far := timestamppb.New(time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC))

	// Act
	_, _, err := DefaultLimits().logRange(far, far, testNow)
	_, _, err2 := DefaultLimits().logRange(timestamppb.New(time.Unix(-62135596800, 0)), timestamppb.New(time.Unix(-62135596800+60, 0)), testNow)

	// Assert
	require.ErrorIs(t, err, ErrInvalidArgument)
	require.ErrorIs(t, err2, ErrInvalidArgument)
}
