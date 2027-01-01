package repoconfig

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseReadsTheFile(t *testing.T) {
	config, err := Parse([]byte(`
checks:
  - name: test
    run: ./scripts/check.sh test
    paths: ["**/*.go"]
    timeout: 5m
  - {name: docs, run: make docs}
maxFixAttempts: 0
protectedPaths: [scripts/check.sh]
testPaths: ["**/*_test.go"]
instructions: [docs/Rules for agents.md, AGENTS.md]
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(config.Checks) != 2 || config.MaxFixAttempts != 0 {
		t.Fatalf("config = %+v", config)
	}
	first, second := config.Checks[0], config.Checks[1]
	if first.Name != "test" || first.Run != "./scripts/check.sh test" || first.Timeout != 5*time.Minute {
		t.Errorf("first = %+v", first)
	}
	if !first.AppliesTo([]string{"README.md", "a/b.go"}) || first.AppliesTo([]string{"README.md"}) {
		t.Error("paths do not choose the check")
	}
	if second.Timeout != defaultTimeout || !second.AppliesTo([]string{"README.md"}) {
		t.Errorf("second = %+v", second)
	}
	if !config.Protected.Match("Scripts/check.sh") || config.Protected.Match("scripts/other.sh") {
		t.Error("protectedPaths")
	}
	if !config.Tests.Match("a/b_test.go") || config.Tests.Match("a/b.go") {
		t.Error("testPaths")
	}
	if want := []string{"docs/Rules for agents.md", "AGENTS.md"}; !slices.Equal(config.Instructions, want) {
		t.Errorf("instructions = %q", config.Instructions)
	}
}

func TestParseDefaults(t *testing.T) {
	config, err := Parse([]byte("protectedPaths: [x]\n"))
	if err != nil || config.MaxFixAttempts != defaultAttempts || len(config.Checks) != 0 || !config.Tests.Empty() || config.Instructions != nil {
		t.Errorf("config = %+v, err = %v", config, err)
	}
}

func TestParseRefuses(t *testing.T) {
	check := func(rest string) string { return "checks: [{name: a, run: b, " + rest + "}]" }
	tests := map[string]string{
		"nothing":               "",
		"only a comment":        "# checks:\n",
		"null":                  "null",
		"checks without value":  "checks:\n#  - name: a\n",
		"paths without value":   check("paths: "),
		"a list":                "- a",
		"an unknown key":        "check: []",
		"an unknown check key":  check("path: [x]"),
		"two documents":         "checks: []\n---\nchecks: []",
		"a key twice":           "checks: []\nchecks: []",
		"an alias":              "protectedPaths: &a [x]\ntestPaths: *a",
		"a key that is no name": "{[a]: b}",
		"no name":               "checks: [{run: b}]",
		"a name with markup":    "checks: [{name: 'a`b', run: b}]",
		"a name twice":          "checks: [{name: a, run: b}, {name: a, run: c}]",
		"no command":            "checks: [{name: a, run: ' '}]",
		"a long command":        "checks: [{name: a, run: " + strings.Repeat("x", maxRunBytes+1) + "}]",
		"a bad timeout":         check("timeout: soon"),
		"a timeout of a number": check("timeout: 10"),
		"a long timeout":        check("timeout: 2h"),
		"empty paths":           check("paths: []"),
		"a bad pattern":         check("paths: ['[']"),
		"a pattern outside":     "protectedPaths: [../x]",
		"an absolute pattern":   "testPaths: [/x]",
		"a long pattern":        "testPaths: [" + strings.Repeat("x", maxPatternBytes+1) + "]",
		"many patterns":         "testPaths: [" + strings.Repeat("x,", maxPatterns+1) + "]",
		"negative attempts":     "maxFixAttempts: -1",
		"many attempts":         "maxFixAttempts: 6",
		"empty instructions":    "instructions: []",
		"instructions outside":  "instructions: [../x]",
		"absolute instructions": "instructions: [/x]",
		"a dot in the path":     "instructions: [./x]",
		"a directory":           "instructions: [docs/]",
		"a backslash":           `instructions: ['docs\\x']`,
		"a pattern":             "instructions: ['docs/*.md']",
		"a class of a pattern":  "instructions: ['docs/[a].md']",
		"a choice of a pattern": "instructions: ['{a,b}.md']",
		"a line break":          `instructions: ["a\nb"]`,
		"a hidden character":    `instructions: ["a\u202Eb"]`,
		"a file twice":          "instructions: [x, x]",
		"a long file name":      "instructions: [" + strings.Repeat("x", maxPatternBytes+1) + "]",
		"a large file":          "#" + strings.Repeat("x", MaxBytes),
		"not YAML":              "a: [",
	}
	var many strings.Builder
	many.WriteString("checks:\n")
	for i := range maxChecks + 1 {
		fmt.Fprintf(&many, "- {name: c%d, run: x}\n", i)
	}
	tests["many checks"] = many.String()
	many.Reset()
	many.WriteString("instructions:\n")
	for i := range maxInstructions + 1 {
		fmt.Fprintf(&many, "- f%d\n", i)
	}
	tests["many instructions"] = many.String()
	for name, text := range tests {
		t.Run(name, func(t *testing.T) {
			if config, err := Parse([]byte(text)); err == nil || !strings.HasPrefix(err.Error(), FileName) {
				t.Errorf("config = %+v, err = %v", config, err)
			}
		})
	}
}

// Equal keys, of which the decoder reports every pair.
func TestParseIsNotOverwhelmed(t *testing.T) {
	start := time.Now()
	for _, key := range []string{"a: 1\n", "? [a]\n: 1\n"} {
		if _, err := Parse([]byte(strings.Repeat(key, MaxBytes/len(key)))); err == nil || len(err.Error()) > 1000 {
			t.Errorf("err = %.200v", err)
		}
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("took %s", took)
	}
}

// A change is reviewed unless the owners say otherwise, also in a repository without the file.
func TestParseReadsWhetherChangesAreReviewed(t *testing.T) {
	for text, skip := range map[string]bool{"protectedPaths: [x]": false, "review: true": false, "review: false": true} {
		if config, err := Parse([]byte(text)); err != nil || config.SkipReview != skip {
			t.Errorf("%s: skip = %v, err = %v", text, config.SkipReview, err)
		}
	}
	if None().SkipReview {
		t.Error("a repository without the file is not reviewed")
	}
	for _, text := range []string{"review:", "review: maybe", "review: {model: x}"} {
		if _, err := Parse([]byte(text)); err == nil {
			t.Errorf("%q is accepted", text)
		}
	}
}
