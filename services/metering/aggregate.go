package metering

import (
	"time"

	"github.com/shopspring/decimal"
)

// Observation is one source measurement of a snapshot meter for one project.
// MeasuredAt is the source's own measurement time, not when we sampled it.
type Observation struct {
	MeasuredAt time.Time
	Value      int64
}

// HourAggregate is the result of folding one hour's observations.
// Quantity is nil exactly when Complete is false: a hour with too few
// measurements is a gap, and the mean of the survivors must not be stored.
type HourAggregate struct {
	Quantity *decimal.Decimal
	Complete bool
}

// AggregateHour folds snapshot observations into the hour [hour, hour+1h) as
// mean value x 3600 (e.g. byte-seconds). Observations are de-duplicated by
// MeasuredAt, because the sampling interval (about 10 minutes) is shorter than
// a source's measurement period (storage: 15 minutes), so the same measurement
// is seen more than once. The hour is complete when at least half of the
// measurements the source is expected to have made (hour / measurePeriod) were
// seen; the threshold is on measurements, never on sample rows.
func AggregateHour(observations []Observation, hour time.Time, measurePeriod time.Duration) HourAggregate {
	end := hour.Add(time.Hour)
	distinct := make(map[time.Time]int64, len(observations))
	for _, o := range observations {
		if o.MeasuredAt.Before(hour) || !o.MeasuredAt.Before(end) {
			continue
		}
		distinct[o.MeasuredAt.UTC()] = o.Value
	}

	expected := int(time.Hour / measurePeriod)
	needed := (expected + 1) / 2
	if len(distinct) == 0 || len(distinct) < needed {
		return HourAggregate{}
	}

	sum := decimal.Zero
	for _, v := range distinct {
		sum = sum.Add(decimal.NewFromInt(v))
	}
	mean := sum.Div(decimal.NewFromInt(int64(len(distinct))))
	quantity := mean.Mul(decimal.NewFromInt(int64(time.Hour / time.Second)))
	return HourAggregate{Quantity: &quantity, Complete: true}
}

// SourceCovered reports whether the source itself measured enough of the hour,
// judged on the distinct times of all its series by the same rule as
// AggregateHour. When it did not, the source was down and every series is a gap.
func SourceCovered(sourceTimes []Observation, hour time.Time, measurePeriod time.Duration) bool {
	return AggregateHour(sourceTimes, hour, measurePeriod).Complete
}

// WithinLifetime reports whether a series' missing measurements are explained
// by the Project not existing yet or any more: every measurement the series has
// is one the source made, and the series has no hole between its first and last
// measurement. A series with a hole in the middle is a real gap.
func WithinLifetime(own, sourceTimes []Observation, hour time.Time) bool {
	end := hour.Add(time.Hour)
	inHour := func(t time.Time) bool { return !t.Before(hour) && t.Before(end) }

	source := make(map[time.Time]struct{}, len(sourceTimes))
	for _, o := range sourceTimes {
		if inHour(o.MeasuredAt) {
			source[o.MeasuredAt.UTC()] = struct{}{}
		}
	}
	mine := make(map[time.Time]struct{}, len(own))
	var first, last time.Time
	for _, o := range own {
		t := o.MeasuredAt.UTC()
		if !inHour(t) {
			continue
		}
		if _, ok := source[t]; !ok {
			return false
		}
		if len(mine) == 0 || t.Before(first) {
			first = t
		}
		if len(mine) == 0 || t.After(last) {
			last = t
		}
		mine[t] = struct{}{}
	}
	if len(mine) == 0 {
		return false
	}
	for t := range source {
		if t.Before(first) || t.After(last) {
			continue
		}
		if _, ok := mine[t]; !ok {
			return false
		}
	}
	return true
}
