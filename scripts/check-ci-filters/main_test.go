package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestMatchesAny_globSemantics(t *testing.T) {
	tests := []struct {
		name     string
		patterns []string
		path     string
		want     bool
	}{
		{"double star matches nested file", []string{"db/**"}, "db/repo/a.go", true},
		{"double star matches direct child", []string{"db/**"}, "db/a.go", true},
		{"double star does not match sibling prefix", []string{"db/**"}, "dbx/a.go", false},
		{"single star stays within one directory", []string{"db/*.go"}, "db/a.go", true},
		{"single star does not cross directories", []string{"db/*.go"}, "db/repo/a.go", false},
		{"leading double star matches root file", []string{"**/*.go"}, "main.go", true},
		{"leading double star matches nested file", []string{"**/*.go"}, "a/b/c.go", true},
		{"leading double star respects the extension", []string{"**/*.go"}, "a/b/c.md", false},
		{"literal path matches exactly", []string{"go.mod"}, "go.mod", true},
		{"literal dot is not a wildcard", []string{"go.mod"}, "goxmod", false},
		{"no patterns match nothing", nil, "a.go", false},
		{"any one of several patterns is enough", []string{"x/**", "y/**"}, "y/a.go", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			got := matchesAny(tt.patterns, tt.path)

			// Assert
			if got != tt.want {
				t.Fatalf("matchesAny(%v, %q) = %v, want %v", tt.patterns, tt.path, got, tt.want)
			}
		})
	}
}

func TestParseList_collectsRepoRelativeFiles(t *testing.T) {
	// Arrange: Dir|Main|GoFiles|TestGoFiles|XTestGoFiles|EmbedFiles|TestEmbedFiles|XTestEmbedFiles
	out := "/repo/db/repo|true|a.go,b.go|a_test.go||||\n" +
		"/repo/services/ai|true|g.go|||designguides/x.md,designguides/y.md||\n" +
		"/usr/lib/go/src/fmt|false|print.go||||\n" +
		"/other/mod|true|z.go||||\n"

	// Act
	got := parseList(out, "/repo")

	// Assert
	want := []string{
		"db/repo/a.go", "db/repo/a_test.go", "db/repo/b.go",
		"services/ai/designguides/x.md", "services/ai/designguides/y.md", "services/ai/g.go",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseList = %v, want %v", got, want)
	}
}

func TestParseList_skipsGeneratedFilesWithAbsolutePaths(t *testing.T) {
	// Arrange: the synthesized "<pkg>.test" main package lists its generated
	// _testmain.go as an absolute build-cache path.
	out := "/repo/pkg/x|true|a.go,/home/u/.cache/go-build/de/abc-d|||||\n"

	// Act
	got := parseList(out, "/repo")

	// Assert
	want := []string{"pkg/x/a.go"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseList = %v, want %v", got, want)
	}
}

func TestLoadFilters_readsPathsFilterStep(t *testing.T) {
	// Arrange
	path := filepath.Join(t.TempDir(), "ci.yml")
	workflow := `jobs:
  build:
    steps:
      - uses: actions/checkout@v4
  changes:
    steps:
      - uses: dorny/paths-filter@v3
        with:
          filters: |
            go:
              - '**/*.go'
            db:
              - 'db/**'
              - 'go.mod'
`
	if err := os.WriteFile(path, []byte(workflow), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	got, err := loadFilters(path)

	// Assert
	if err != nil {
		t.Fatalf("loadFilters: %v", err)
	}
	want := map[string][]string{"go": {"**/*.go"}, "db": {"db/**", "go.mod"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("loadFilters = %v, want %v", got, want)
	}
}

func TestLoadFilters_errorsWhenNoPathsFilterStep(t *testing.T) {
	// Arrange
	path := filepath.Join(t.TempDir(), "ci.yml")
	if err := os.WriteFile(path, []byte("jobs:\n  a:\n    steps:\n      - uses: actions/checkout@v4\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	_, err := loadFilters(path)

	// Assert
	if err == nil {
		t.Fatal("loadFilters succeeded without a paths-filter step, want error")
	}
}

func TestDirsOf_returnsSortedUniqueDirectories(t *testing.T) {
	// Act
	got := dirsOf([]string{"b/x.go", "a/y.go", "b/z.go"})

	// Assert
	want := []string{"a", "b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("dirsOf = %v, want %v", got, want)
	}
}

func TestUncovered_reportsFilesNoPatternMatches(t *testing.T) {
	// Arrange
	files := []string{"db/a.go", "pkg/x/b.go", "services/ai/designguides/x.md"}

	// Act
	got := uncovered(files, []string{"db/**", "pkg/**"})

	// Assert
	want := []string{"services/ai/designguides/x.md"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("uncovered = %v, want %v", got, want)
	}
}

func TestChecks_defineExactlyOneSourceOfPackages(t *testing.T) {
	for _, c := range checks {
		t.Run(c.filter, func(t *testing.T) {
			// Assert
			if (c.set == "") == (len(c.patterns) == 0) {
				t.Fatalf("check %q must set exactly one of set or patterns (set=%q patterns=%v)", c.filter, c.set, c.patterns)
			}
		})
	}
}
