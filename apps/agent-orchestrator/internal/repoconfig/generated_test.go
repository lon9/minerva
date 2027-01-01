package repoconfig

import (
	"testing"
	"time"
)

func TestParseReadsGeneratedFiles(t *testing.T) {
	config, err := Parse([]byte("generated: {paths: ['gen/**', '**/*.pb.go'], run: make gen, timeout: 3m}"))

	if err != nil {
		t.Fatal(err)
	}
	got := config.Generated
	if got == nil || got.Run != "make gen" || got.Timeout != 3*time.Minute {
		t.Fatalf("generated = %+v", got)
	}
	for path, want := range map[string]bool{"gen/a.txt": true, "x/y.pb.go": true, "main.go": false, "Gen/a.txt": false} {
		if got.Matches(path) != want {
			t.Errorf("Matches(%q) = %t", path, !want)
		}
	}
}

func TestNoFileIsGeneratedByDefault(t *testing.T) {
	config, err := Parse([]byte("merge: auto"))

	if err != nil || config.Generated != nil {
		t.Errorf("generated = %+v, err = %v", config.Generated, err)
	}
}

func TestParseRefusesUnclearGeneratedSettings(t *testing.T) {
	for name, text := range map[string]string{
		"no paths":      "generated: {run: make gen}",
		"empty paths":   "generated: {paths: [], run: make gen}",
		"no command":    "generated: {paths: ['gen/**']}",
		"blank command": "generated: {paths: ['gen/**'], run: '  '}",
		"long timeout":  "generated: {paths: ['gen/**'], run: x, timeout: 2h}",
		"unknown key":   "generated: {paths: ['gen/**'], run: x, verify: y}",
	} {
		if _, err := Parse([]byte(text)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
