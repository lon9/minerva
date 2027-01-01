package repoconfig

import "testing"

func TestRefactoringIsProposedOnlyIfThePlanningAsksForIt(t *testing.T) {
	for data, want := range map[string]bool{
		`planning: {at: "03:00"}`:                     false,
		`planning: {at: "03:00", refactoring: false}`: false,
		`planning: {at: "03:00", refactoring: true}`:  true,
	} {
		config, err := Parse([]byte(data))
		if err != nil || config.Planning == nil || config.Planning.Refactoring != want {
			t.Errorf("%s: planning = %+v, err = %v", data, config.Planning, err)
		}
	}
}
