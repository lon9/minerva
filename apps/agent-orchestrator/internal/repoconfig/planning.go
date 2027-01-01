package repoconfig

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode"
)

// PlanSchedule is the name under which planning is scheduled. No schedule of a repository can have it.
const PlanSchedule = "_plan"

const maxPlanPaths = 20

// Planning is the look for defects that begins by itself.
type Planning struct {
	Schedule
	// Paths are the directories that are looked at, or nil for all of the repository.
	Paths []string
	// Refactoring has the plan also propose changes of the structure that keep the behaviour.
	Refactoring bool
}

type planningEntry struct {
	At    string    `yaml:"at"`
	Days  *[]string `yaml:"days"`
	Paths *[]string `yaml:"paths"`
	// Refactoring is off unless the file says otherwise.
	Refactoring bool `yaml:"refactoring"`
}

func (e planningEntry) read() (*Planning, error) {
	// A schedule without a task of its own: the application says what is done.
	schedule, err := scheduleEntry{Name: PlanSchedule, At: e.At, Days: e.Days, Issue: "Look for defects in the code."}.read()
	if err != nil {
		return nil, err
	}
	planning := &Planning{Schedule: schedule, Refactoring: e.Refactoring}
	if e.Paths == nil {
		return planning, nil
	}
	if len(*e.Paths) == 0 || len(*e.Paths) > maxPlanPaths {
		return nil, fmt.Errorf("paths must name from 1 to %d directories; leave it out for all of the repository", maxPlanPaths)
	}
	for _, name := range *e.Paths {
		cleaned := strings.TrimSuffix(name, "/")
		switch {
		case cleaned == "" || path.IsAbs(cleaned) || path.Clean(cleaned) != cleaned || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../"):
			return nil, fmt.Errorf("%q: it must be a directory of the repository", name)
		case strings.ContainsAny(cleaned, "*?[]{}") || strings.ContainsFunc(cleaned, func(r rune) bool { return !unicode.IsPrint(r) }):
			return nil, errors.New("paths are names of directories, not patterns")
		case slices.Contains(planning.Paths, cleaned):
			return nil, fmt.Errorf("%q is there twice", cleaned)
		}
		planning.Paths = append(planning.Paths, cleaned)
	}
	return planning, nil
}
