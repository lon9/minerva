package metering

import (
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
)

// ErrInvalidArgument wraps every input-validation failure of a usage query.
var ErrInvalidArgument = errors.New("metering: invalid argument")

func invalidArgument(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidArgument, fmt.Sprintf(format, args...))
}

// Granularity is the period one point of a usage series covers (UTC).
type Granularity int

const (
	GranularityHour Granularity = iota + 1
	GranularityDay
	GranularityMonth
)

// GroupBy is how a usage series is split.
type GroupBy int

const (
	// GroupByNone sums the services of a meter into one series.
	GroupByNone GroupBy = iota
	// GroupByService keeps one series per (meter, service).
	GroupByService
)

// UsageQuery asks for one Project's usage in [Start, End).
type UsageQuery struct {
	ProjectID string
	// OrganizationID, when set, restricts the query to the rows recorded under that
	// Organization (the Organization owner's read of a deleted Project, IMP-49).
	OrganizationID string
	Start, End     time.Time
	Granularity    Granularity
	// Meters narrows the meters; empty means all.
	Meters  []string
	GroupBy GroupBy
	// Services narrows the services of both the sums and the breakdown; empty means all.
	Services []string
}

// UsagePoint is one period of a series. Quantity sums the complete parts of the period and is
// nil when none was complete (never 0). Complete is true only when the whole period is.
type UsagePoint struct {
	Start    time.Time
	Quantity *decimal.Decimal
	Complete bool
}

// UsageSeries is the time series of one meter, and of one service under GroupByService.
type UsageSeries struct {
	Meter   string
	Service string
	Unit    string
	Points  []UsagePoint
}

// UsageResult is the answer to a UsageQuery. IncompletePeriods counts the points that are not
// complete.
type UsageResult struct {
	Series            []UsageSeries
	IncompletePeriods int
}
