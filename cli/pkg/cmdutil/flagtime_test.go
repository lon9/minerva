package cmdutil_test

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/spf13/pflag"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

func TestParseTimeFlag_AcceptsADateAndAnRFC3339Time(t *testing.T) {
	want := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	for _, value := range []string{"2026-10-01", "2026-10-01T00:00:00Z", "2026-10-01T09:00:00+09:00"} {
		got, err := cmdutil.ParseTimeFlag("--start", value)
		if err != nil || !got.Equal(want) {
			t.Errorf("ParseTimeFlag(%q) = %v, %v, want %v", value, got, err, want)
		}
	}
}

func TestParseTimeFlag_NamesTheFlagOfABadValue(t *testing.T) {
	for _, value := range []string{"", "yesterday", "1 Oct 2026"} {
		if _, err := cmdutil.ParseTimeFlag("--end", value); err == nil || !strings.Contains(err.Error(), "--end") {
			t.Errorf("ParseTimeFlag(%q) error = %v, want one naming --end", value, err)
		}
	}
}

func TestParseOptionalTimeFlag_EmptyIsTheZeroTime(t *testing.T) {
	got, err := cmdutil.ParseOptionalTimeFlag("--start", "")
	if err != nil || !got.IsZero() {
		t.Errorf("got %v, %v, want the zero time", got, err)
	}
}

func TestSinceVar(t *testing.T) {
	const fallback = time.Hour
	for _, tc := range []struct {
		value string
		want  time.Duration
	}{{"30m", 30 * time.Minute}, {"36h", 36 * time.Hour}, {"7d", 7 * 24 * time.Hour}} {
		if got, err := parseSince(tc.value, fallback); err != nil || got != tc.want {
			t.Errorf("--since %s = %v, %v, want %v", tc.value, got, err, tc.want)
		}
	}
	for _, bad := range []string{"", "0", "0d", "-1h", "-2d", "1.5d", "soon"} {
		if got, err := parseSince(bad, fallback); err == nil {
			t.Errorf("--since %q = %v, want an error", bad, got)
		}
	}
}

func parseSince(value string, fallback time.Duration) (time.Duration, error) {
	var got time.Duration
	flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
	flags.SetOutput(io.Discard)
	cmdutil.SinceVar(flags, &got, fallback, "how far back to read")
	err := flags.Parse([]string{"--since", value})
	return got, err
}

func TestSinceVar_ShowsItsDefaultInDays(t *testing.T) {
	var got time.Duration
	flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
	cmdutil.SinceVar(flags, &got, 7*24*time.Hour, "how far back to read")
	if got != 7*24*time.Hour || !strings.Contains(flags.FlagUsages(), "(default 7d)") {
		t.Errorf("default = %v, usage = %q", got, flags.FlagUsages())
	}
}
