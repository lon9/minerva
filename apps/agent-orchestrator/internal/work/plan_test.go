package work

import "testing"

func TestPlanningStopsWhenItsWorkIsTurnedDownOrComesToNothing(t *testing.T) {
	c, m, f, n := OutcomeClosed, OutcomeMerged, OutcomeFailed, OutcomeNotFound
	for name, tc := range map[string]struct {
		decided []Outcome
		stops   bool
	}{
		"nothing decided":                 {},
		"half closed":                     {decided: []Outcome{c, m, c, m, c, m, c, m, c, m}, stops: true},
		"four closed":                     {decided: []Outcome{c, c, c, c, m, m, m, m, m, m}},
		"failures do not hide the closed": {decided: []Outcome{c, f, c, f, c, m, c, m, c}, stops: true},
		"five in a row came to nothing":   {decided: []Outcome{f, n, f, n, f, m}, stops: true},
		"one of the last five was merged": {decided: []Outcome{f, f, f, f, m, f, f}},
		"old decisions no longer count":   {decided: []Outcome{m, m, m, m, m, m, m, m, m, m, c, c, c, c, c}},
	} {
		if got := PlanningStops(tc.decided); (got != "") != tc.stops {
			t.Errorf("%s: %q", name, got)
		}
	}
}
