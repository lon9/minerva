package agent

import (
	"context"
	"errors"

	"github.com/lon9/minerva/pkg/llm"
)

// ErrDailyLimitExceeded means the credential's daily hard limit was reached, so
// the run stopped (or never started). The partial Result is returned with it.
var ErrDailyLimitExceeded = errors.New("agent: daily limit exceeded")

// QuotaLevel is how a credential's day compares with its limits.
type QuotaLevel int

const (
	QuotaOK QuotaLevel = iota
	// QuotaSoft means the soft limit is crossed: the run continues and the
	// caller is told through Result.SoftLimitReached.
	QuotaSoft
	// QuotaHard means the hard limit is crossed: no further model call or tool
	// run may start.
	QuotaHard
)

// Quota meters a run against the daily limits of the credential it uses. Both
// methods fail closed: an error stops the run.
type Quota interface {
	// Check reports the level before the run starts.
	Check(ctx context.Context) (QuotaLevel, error)
	// Record adds one model call's usage to the day and reports the new level.
	Record(ctx context.Context, usage llm.Usage) (QuotaLevel, error)
}
