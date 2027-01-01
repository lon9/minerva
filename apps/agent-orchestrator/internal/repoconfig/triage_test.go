package repoconfig

import "testing"

func TestTasksAreTriagedOnlyIfTheFileSaysSo(t *testing.T) {
	for data, want := range map[string]bool{"triage: true": true, "triage: false": false, "merge: auto": false} {
		config, err := Parse([]byte(data))
		if err != nil || config.Triage != want {
			t.Errorf("%s: %v, err = %v", data, config.Triage, err)
		}
	}
	if None().Triage {
		t.Error("triaged without a file")
	}
	if _, err := Parse([]byte("triage: yes please")); err == nil {
		t.Error("accepted")
	}
}
