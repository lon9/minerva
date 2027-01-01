package metering

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

var hour = time.Date(2026, 10, 22, 9, 0, 0, 0, time.UTC)

func at(minute int) time.Time { return hour.Add(time.Duration(minute) * time.Minute) }

func TestAggregateHour_AveragesDistinctMeasurementsTimesSeconds(t *testing.T) {
	// Arrange: a 15-minute source is measured 4 times per hour.
	obs := []Observation{
		{MeasuredAt: at(0), Value: 100},
		{MeasuredAt: at(15), Value: 200},
		{MeasuredAt: at(30), Value: 300},
		{MeasuredAt: at(45), Value: 400},
	}

	// Act
	got := AggregateHour(obs, hour, 15*time.Minute)

	// Assert
	if !got.Complete {
		t.Fatalf("Complete = false, want true")
	}
	if want := decimal.NewFromInt(250 * 3600); !got.Quantity.Equal(want) {
		t.Fatalf("Quantity = %s, want %s", got.Quantity, want)
	}
}

func TestAggregateHour_CountsEachMeasurementOnceEvenIfSampledTwice(t *testing.T) {
	// Arrange: sampling every ~10 minutes sees the 15-minute source's same
	// measured_at twice. The duplicate must not skew the mean.
	obs := []Observation{
		{MeasuredAt: at(0), Value: 100},
		{MeasuredAt: at(0), Value: 100},
		{MeasuredAt: at(0), Value: 100},
		{MeasuredAt: at(15), Value: 500},
	}

	// Act
	got := AggregateHour(obs, hour, 15*time.Minute)

	// Assert: mean of {100, 500}, not of {100,100,100,500}.
	if want := decimal.NewFromInt(300 * 3600); !got.Quantity.Equal(want) {
		t.Fatalf("Quantity = %s, want %s", got.Quantity, want)
	}
}

func TestAggregateHour_ThresholdIsHalfOfExpectedMeasurementsNotSampleCount(t *testing.T) {
	tests := []struct {
		name         string
		measurements int
		period       time.Duration
		wantComplete bool
	}{
		{"15m source with 2 of 4 is complete", 2, 15 * time.Minute, true},
		{"15m source with 1 of 4 is incomplete", 1, 15 * time.Minute, false},
		{"10m source with 3 of 6 is complete", 3, 10 * time.Minute, true},
		{"10m source with 2 of 6 is incomplete", 2, 10 * time.Minute, false},
		{"no measurements is incomplete", 0, 15 * time.Minute, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			var obs []Observation
			for i := 0; i < tt.measurements; i++ {
				obs = append(obs, Observation{MeasuredAt: hour.Add(time.Duration(i) * tt.period), Value: 10})
			}

			// Act
			got := AggregateHour(obs, hour, tt.period)

			// Assert
			if got.Complete != tt.wantComplete {
				t.Fatalf("Complete = %v, want %v", got.Complete, tt.wantComplete)
			}
		})
	}
}

func TestAggregateHour_IncompleteHourHasNoQuantity(t *testing.T) {
	// Arrange: one of four expected measurements.
	obs := []Observation{{MeasuredAt: at(0), Value: 999}}

	// Act
	got := AggregateHour(obs, hour, 15*time.Minute)

	// Assert: the surviving sample's mean must not leak out as a quantity.
	if got.Complete || got.Quantity != nil {
		t.Fatalf("got = %+v, want incomplete with nil Quantity", got)
	}
}

func TestAggregateHour_IgnoresMeasurementsOutsideTheHour(t *testing.T) {
	// Arrange
	obs := []Observation{
		{MeasuredAt: at(-15), Value: 1_000_000},
		{MeasuredAt: at(0), Value: 100},
		{MeasuredAt: at(15), Value: 100},
		{MeasuredAt: at(60), Value: 1_000_000},
	}

	// Act
	got := AggregateHour(obs, hour, 15*time.Minute)

	// Assert: [start, end) - the end instant belongs to the next hour.
	if want := decimal.NewFromInt(100 * 3600); got.Quantity == nil || !got.Quantity.Equal(want) {
		t.Fatalf("Quantity = %v, want %s", got.Quantity, want)
	}
}

func obsAt(minutes ...int) []Observation {
	out := make([]Observation, 0, len(minutes))
	for _, m := range minutes {
		out = append(out, Observation{MeasuredAt: at(m), Value: 1})
	}
	return out
}

func TestWithinLifetime(t *testing.T) {
	// Arrange: a 5-minute source measured 12 times; p is the series under test.
	all := []int{0, 5, 10, 15, 20, 25, 30, 35, 40, 45, 50, 55}
	sourceTimes := obsAt(all...)
	tests := []struct {
		name string
		own  []int
		want bool
	}{
		{"created mid-hour", []int{40, 45, 50, 55}, true},
		{"deleted mid-hour", []int{0, 5, 10}, true},
		{"created and deleted within the hour", []int{20, 25, 30}, true},
		{"gap in the middle of its own series", []int{0, 5, 40, 45}, false},
		{"no measurement at all", nil, false},
		{"measurement the source never made", []int{3}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got := WithinLifetime(obsAt(tc.own...), sourceTimes, hour)

			// Assert
			if got != tc.want {
				t.Fatalf("WithinLifetime = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSourceCovered_FollowsTheHalfOfExpectedMeasurementsRule(t *testing.T) {
	if !SourceCovered(obsAt(0, 15), hour, 15*time.Minute) {
		t.Fatal("2 of 4 measurements: want covered")
	}
	if SourceCovered(obsAt(0), hour, 15*time.Minute) {
		t.Fatal("1 of 4 measurements: want not covered")
	}
}
