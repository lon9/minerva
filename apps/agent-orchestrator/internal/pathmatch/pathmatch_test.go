package pathmatch

import "testing"

func TestMatch(t *testing.T) {
	tests := []struct {
		pattern, path string
		exact, loose  bool
	}{
		{"**/*.go", "main.go", true, true},
		{"**/*.go", "a/b/main.go", true, true},
		{"**/*.go", "a/main.go.txt", false, false},
		{"*.go", "a/main.go", false, false},
		{"scripts/check.sh", "scripts/check.sh", true, true},
		{"scripts/check.sh", "Scripts/Check.sh", false, true},
		{"scripts/check.sh", "scripts./check.sh ", false, true},
		{"Scripts/check.sh", "scripts/check.sh", false, true},
		{"caf\u00e9/*", "cafe\u0301/x", false, true},
		// A directory covers what is below it.
		{"scripts", "scripts/deep/x", true, true},
		{"scripts/", "scripts/x", true, true},
		{"scripts/**", "scripts/x/y", true, true},
		{"**/testdata", "a/testdata/b/c", true, true},
		{"scripts", "scripts2/x", false, false},
		{"scripts/x", "scripts", false, false},
		{"src/{a,b}/*.ts", "src/b/x.ts", true, true},
	}
	for _, tt := range tests {
		for name, c := range map[string]struct {
			compile func([]string) (Set, error)
			want    bool
		}{"exact": {Compile, tt.exact}, "loose": {CompileLoose, tt.loose}} {
			set, err := c.compile([]string{"other", tt.pattern})
			if err != nil {
				t.Fatal(err)
			}
			if got := set.Match(tt.path); got != c.want {
				t.Errorf("%s: %q on %q = %v", name, tt.pattern, tt.path, got)
			}
		}
	}
}

func TestCompileRefusesWhatWouldNeverMatch(t *testing.T) {
	for _, pattern := range []string{"", "/abs", "./x", "../x", "a//b", "a/./b", "...", "[", "{a", `a\b`} {
		for _, compile := range []func([]string) (Set, error){Compile, CompileLoose} {
			if _, err := compile([]string{pattern}); err == nil {
				t.Errorf("%q was accepted", pattern)
			}
		}
	}
}

func TestWithFilesAddsToACopy(t *testing.T) {
	set, err := CompileLoose([]string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	more := set.WithFiles([]string{"Docs/B.md"})
	if !more.Match("a") || !more.Match("docs/b.md") || set.Match("docs/b.md") {
		t.Errorf("set = %v, more = %v", set, more)
	}
}
