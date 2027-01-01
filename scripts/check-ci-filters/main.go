// Command check-ci-filters verifies that the dorny/paths-filter globs in
// .github/workflows/ci.yml cover every file a CI job actually depends on.
//
// The filters decide which CI jobs run on a pull request, and they are
// maintained by hand. When a package gains a new import the filter silently
// goes stale and a PR touching that dependency skips the job that would have
// caught the break. This tool computes each job's real dependency closure with
// `go list -deps -test` (including //go:embed files) and fails if any file in
// it is matched by none of the job's filter globs.
//
// Run from the repository root: go run ./scripts/check-ci-filters
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const workflowPath = ".github/workflows/ci.yml"

// listTemplate prints, per package: Dir|Main|GoFiles|TestGoFiles|XTestGoFiles|
// EmbedFiles|TestEmbedFiles|XTestEmbedFiles (file lists comma-separated).
const listTemplate = `{{.Dir}}|{{with .Module}}{{.Main}}{{end}}|{{join .GoFiles ","}}|{{join .TestGoFiles ","}}|{{join .XTestGoFiles ","}}|{{join .EmbedFiles ","}}|{{join .TestEmbedFiles ","}}|{{join .XTestEmbedFiles ","}}`

// ciPackagesScript prints the package sets the CI test jobs run; ci.yml calls
// the same script, so the two cannot drift apart.
const ciPackagesScript = "scripts/ci-go-packages.sh"

// check ties a paths-filter name to the Go packages the matching CI job tests.
// Exactly one of set (a scripts/ci-go-packages.sh set name) or patterns
// (`go list` patterns mirroring the job's `go test` arguments) is given.
type check struct {
	filter   string
	set      string
	patterns []string
}

var checks = []check{
	{filter: "go", set: "unit"},
	{filter: "db_repo", patterns: []string{"./db/repo"}},
	{filter: "db_auditch", patterns: []string{"./db/auditch"}},
	{filter: "db_other", set: "db-other"},
	// The dedicated shards carved out of db-other share its filter.
	{filter: "db_other", patterns: []string{"./db/projectrepo", "./db/auditchrepo", "./db/notificationrepo"}},
	{filter: "e2e_go", patterns: []string{"./e2e/..."}},
	{filter: "go_docker", set: "docker"},
	// The CRD schema suite of the go-envtest-crds job.
	{filter: "go_envtest_crds", patterns: []string{"./apis/paas/v1beta1"}},
	// The envtest suites of the go-envtest job.
	{filter: "go_envtest", patterns: []string{
		"./deploy/cluster/admission",
		"./services/build",
		"./services/orchestrator",
		"./services/routing",
	}},
	// The platform binaries the images-multiarch job cross-compiles.
	{filter: "images", patterns: []string{"./cmd/..."}},
	{filter: "docs_drift", patterns: []string{
		"./cli/cmd/minerva-docgen",
		"./cli-operator/cmd/minerva-operator-docgen",
		"./services/mcp-adapter/cmd/mcp-docgen",
	}},
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "check-ci-filters:", err)
		os.Exit(1)
	}
}

func run() error {
	root, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("getwd: %w", err)
	}
	filters, err := loadFilters(filepath.Join(root, workflowPath))
	if err != nil {
		return err
	}

	failed := false
	for _, c := range checks {
		patterns, ok := filters[c.filter]
		if !ok {
			return fmt.Errorf("filter %q is not defined in %s", c.filter, workflowPath)
		}
		files, err := closureFiles(c, root)
		if err != nil {
			return fmt.Errorf("filter %q: %w", c.filter, err)
		}
		missing := uncovered(files, patterns)
		if len(missing) == 0 {
			fmt.Printf("ok    %-11s %d files covered\n", c.filter, len(files))
			continue
		}
		failed = true
		fmt.Printf("FAIL  %-11s %d of %d files are matched by no filter glob:\n", c.filter, len(missing), len(files))
		for _, d := range dirsOf(missing) {
			fmt.Printf("        %s\n", d)
		}
	}
	if failed {
		return fmt.Errorf("stale filters in %s: add the directories above to the named filter", workflowPath)
	}
	return nil
}

// loadFilters extracts the dorny/paths-filter `filters` map from the workflow.
func loadFilters(path string) (map[string][]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var wf struct {
		Jobs map[string]struct {
			Steps []struct {
				Uses string `yaml:"uses"`
				With struct {
					Filters string `yaml:"filters"`
				} `yaml:"with"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	for _, job := range wf.Jobs {
		for _, step := range job.Steps {
			if !strings.HasPrefix(step.Uses, "dorny/paths-filter") {
				continue
			}
			var filters map[string][]string
			if err := yaml.Unmarshal([]byte(step.With.Filters), &filters); err != nil {
				return nil, fmt.Errorf("parse paths-filter filters: %w", err)
			}
			return filters, nil
		}
	}
	return nil, fmt.Errorf("no dorny/paths-filter step found in %s", path)
}

// closureFiles returns the repo-relative files in the test dependency closure
// of the check's packages.
func closureFiles(c check, root string) ([]string, error) {
	targets := c.patterns
	if c.set != "" {
		cmd := exec.Command(filepath.Join(root, ciPackagesScript), c.set)
		cmd.Dir = root
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", ciPackagesScript, c.set, err)
		}
		targets = strings.Fields(string(out))
	}
	out, err := goList(root, append([]string{"-deps", "-test", "-f", listTemplate}, targets...)...)
	if err != nil {
		return nil, err
	}
	return parseList(out, root), nil
}

func goList(dir string, args ...string) (string, error) {
	cmd := exec.Command("go", append([]string{"list"}, args...)...)
	cmd.Dir = dir
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go list %s: %w", strings.Join(args, " "), err)
	}
	return string(out), nil
}

// parseList turns `go list` output (see listTemplate) into a sorted,
// de-duplicated list of repo-relative file paths. Packages outside the
// workspace's main modules (the standard library, third-party modules) and
// outside root are ignored.
func parseList(out, root string) []string {
	seen := map[string]struct{}{}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Split(line, "|")
		if len(fields) != 8 || fields[1] != "true" {
			continue
		}
		rel, err := filepath.Rel(root, fields[0])
		if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			continue
		}
		for _, list := range fields[2:] {
			for _, f := range strings.Split(list, ",") {
				// Absolute paths are files the go tool generated into its build
				// cache (the synthesized _testmain.go), not repository files.
				if f == "" || filepath.IsAbs(f) {
					continue
				}
				seen[filepath.ToSlash(filepath.Join(rel, f))] = struct{}{}
			}
		}
	}
	files := make([]string, 0, len(seen))
	for f := range seen {
		files = append(files, f)
	}
	sort.Strings(files)
	return files
}

// uncovered returns the files that no pattern matches.
func uncovered(files, patterns []string) []string {
	var missing []string
	for _, f := range files {
		if !matchesAny(patterns, f) {
			missing = append(missing, f)
		}
	}
	return missing
}

func dirsOf(files []string) []string {
	seen := map[string]struct{}{}
	for _, f := range files {
		seen[filepath.ToSlash(filepath.Dir(f))] = struct{}{}
	}
	dirs := make([]string, 0, len(seen))
	for d := range seen {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	return dirs
}

func matchesAny(patterns []string, path string) bool {
	for _, p := range patterns {
		if globToRegexp(p).MatchString(path) {
			return true
		}
	}
	return false
}

// globToRegexp converts the subset of picomatch syntax used in ci.yml:
// `**/` (zero or more directories), `**` (anything), `*` (within one path
// segment) and literals.
func globToRegexp(glob string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(glob); i++ {
		switch {
		case strings.HasPrefix(glob[i:], "**/"):
			b.WriteString("(?:.*/)?")
			i += 2
		case strings.HasPrefix(glob[i:], "**"):
			b.WriteString(".*")
			i++
		case glob[i] == '*':
			b.WriteString("[^/]*")
		default:
			b.WriteString(regexp.QuoteMeta(string(glob[i])))
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}
