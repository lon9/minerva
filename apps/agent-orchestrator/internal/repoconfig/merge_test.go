package repoconfig

import "testing"

func TestMergingIsAutomaticOnlyWhenTheFileSaysSo(t *testing.T) {
	for data, want := range map[string]bool{
		"merge: auto\n":         true,
		"merge: manual\n":       false,
		"protectedPaths: [a]\n": false,
	} {
		config, err := Parse([]byte(data))
		if err != nil || config.AutoMerge != want {
			t.Errorf("%q: AutoMerge = %v, err = %v", data, config.AutoMerge, err)
		}
	}
}

func TestAnUnknownWayToMergeIsAnError(t *testing.T) {
	for _, data := range []string{"merge: always\n", "merge: true\n", "merge: \"\"\n", "merge: Auto\n"} {
		if _, err := Parse([]byte(data)); err == nil {
			t.Errorf("%q was accepted", data)
		}
	}
}
