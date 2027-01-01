package cmdutil

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/pflag"
)

const (
	dateLayout = "2006-01-02"
	day        = 24 * time.Hour
)

// ParseTimeFlag reads the value of --start or --end: a UTC date (2026-10-01) or
// an RFC 3339 time. Every command takes both forms (ADR-0184). An error names
// the flag; an empty value is one.
func ParseTimeFlag(flag, value string) (time.Time, error) {
	if t, err := time.Parse(dateLayout, value); err == nil {
		return t.UTC(), nil
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s %q must be a UTC date (2026-10-01) or RFC 3339 time: %w", flag, value, err)
	}
	return t.UTC(), nil
}

// ParseOptionalTimeFlag is ParseTimeFlag for a filter: an empty value is the
// zero time, meaning no bound.
func ParseOptionalTimeFlag(flag, value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	return ParseTimeFlag(flag, value)
}

// SinceVar adds --since, how far back a command reads. Every command takes the
// same forms: a Go duration such as 30m or 36h, or whole days such as 7d.
func SinceVar(flags *pflag.FlagSet, target *time.Duration, defaultValue time.Duration, usage string) {
	*target = defaultValue
	flags.Var((*sinceValue)(target), "since", usage)
}

type sinceValue time.Duration

func (v *sinceValue) Type() string { return "duration" }

func (v *sinceValue) String() string {
	d := time.Duration(*v)
	switch {
	case d == 0:
		return ""
	case d%day == 0:
		return strconv.Itoa(int(d/day)) + "d"
	default:
		return d.String()
	}
}

func (v *sinceValue) Set(s string) error {
	d, err := time.ParseDuration(s)
	if days, ok := strings.CutSuffix(s, "d"); ok {
		var n int
		n, err = strconv.Atoi(days)
		d = time.Duration(n) * day
	}
	if err != nil || d <= 0 {
		return fmt.Errorf("want a positive duration such as 36h or 7d")
	}
	*v = sinceValue(d)
	return nil
}
