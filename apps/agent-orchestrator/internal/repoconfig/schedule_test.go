package repoconfig

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func parseSchedules(t *testing.T, list string) []Schedule {
	t.Helper()
	config, err := Parse([]byte("schedules: [" + list + "]"))
	if err != nil {
		t.Fatal(err)
	}
	return config.Schedules
}

func TestParseReadsTheSchedules(t *testing.T) {
	got := parseSchedules(t, `{name: tidy, at: 03:05, days: [fri, mon], issue: " Tidy up\n"}, {name: daily, at: "23:59", issue: x}`)
	if len(got) != 2 || got[0].Name != "tidy" || got[0].Issue != "Tidy up" || got[0].When() != "03:05 mon fri" || got[1].When() != "23:59" {
		t.Errorf("schedules = %+v", got)
	}
}

func TestParseRefusesSchedules(t *testing.T) {
	var many []string
	for i := range maxSchedules + 1 {
		many = append(many, fmt.Sprintf("{name: a%d, at: 03:00, issue: x}", i))
	}
	for name, list := range map[string]string{
		"no name":      "{at: 03:00, issue: x}",
		"bad name":     "{name: A b, at: 03:00, issue: x}",
		"same name":    "{name: a, at: 03:00, issue: x}, {name: a, at: 04:00, issue: x}",
		"no time":      "{name: a, issue: x}",
		"no such time": `{name: a, at: "24:00", issue: x}`,
		"short time":   `{name: a, at: "3:00", issue: x}`,
		"cron":         `{name: a, at: "0 3 * * *", issue: x}`,
		"no days":      "{name: a, at: 03:00, days: [], issue: x}",
		"unknown day":  "{name: a, at: 03:00, days: [monday], issue: x}",
		"day twice":    "{name: a, at: 03:00, days: [mon, mon], issue: x}",
		"no issue":     `{name: a, at: 03:00, issue: " "}`,
		"long issue":   fmt.Sprintf("{name: a, at: 03:00, issue: %s}", strings.Repeat("x", maxScheduleBytes+1)),
		"unknown key":  "{name: a, at: 03:00, issue: x, zone: JST}",
		"too many":     strings.Join(many, ", "),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte("schedules: [" + list + "]")); err == nil {
				t.Error("accepted")
			}
		})
	}
}

func TestLastIsTheLatestTimeThatHasCome(t *testing.T) {
	// 2027-01-06 is a Wednesday.
	now := time.Date(2027, 1, 6, 3, 0, 0, 0, time.UTC)
	for list, want := range map[string]string{
		`{name: a, at: "03:00", issue: x}`:                   "2027-01-06T03:00:00Z",
		`{name: a, at: "03:01", issue: x}`:                   "2027-01-05T03:01:00Z",
		`{name: a, at: "03:00", days: [wed], issue: x}`:      "2027-01-06T03:00:00Z",
		`{name: a, at: "03:01", days: [wed], issue: x}`:      "2026-12-30T03:01:00Z",
		`{name: a, at: "01:00", days: [thu, sun], issue: x}`: "2027-01-03T01:00:00Z",
	} {
		// The clock may be in any zone.
		if got := parseSchedules(t, list)[0].Last(now.In(time.FixedZone("", 9*3600))).Format(time.RFC3339); got != want {
			t.Errorf("%s: last = %s, want %s", list, got, want)
		}
	}
}
