package repoconfig

import (
	"slices"
	"strings"
	"testing"
)

func TestParseReadsThePlanning(t *testing.T) {
	config, err := Parse([]byte("planning: {at: \"03:05\", days: [thu, mon], paths: [services/api/, pkg]}"))
	if err != nil {
		t.Fatal(err)
	}
	p := config.Planning
	if p == nil || p.Name != PlanSchedule || p.When() != "03:05 mon thu" || !slices.Equal(p.Paths, []string{"services/api", "pkg"}) || p.Issue == "" {
		t.Errorf("planning = %+v", p)
	}
}

func TestNothingIsPlannedUnlessTheFileSaysSo(t *testing.T) {
	config, err := Parse([]byte("merge: manual"))
	if err != nil || config.Planning != nil || None().Planning != nil {
		t.Errorf("planning = %+v, err = %v", config.Planning, err)
	}
}

func TestParseRefusesPlanning(t *testing.T) {
	for name, planning := range map[string]string{
		"no time":       `{paths: [a]}`,
		"a bad time":    `{at: "3:00"}`,
		"unknown key":   `{at: "03:00", goals: [a]}`,
		"no paths":      `{at: "03:00", paths: []}`,
		"outside":       `{at: "03:00", paths: [../a]}`,
		"absolute":      `{at: "03:00", paths: [/a]}`,
		"a pattern":     `{at: "03:00", paths: ["a/*"]}`,
		"twice":         `{at: "03:00", paths: [a, a/]}`,
		"too many":      `{at: "03:00", paths: [` + strings.Repeat("a,", 21) + `b]}`,
		"a name is set": `{name: x, at: "03:00"}`,
	} {
		if _, err := Parse([]byte("planning: " + planning)); err == nil {
			t.Errorf("%s: %s was accepted", name, planning)
		}
	}
	// The name that stands for planning is not a schedule's to take.
	if _, err := Parse([]byte(`schedules: [{name: _plan, at: "03:00", issue: x}]`)); err == nil {
		t.Error("a schedule took the name of the planning")
	}
}
