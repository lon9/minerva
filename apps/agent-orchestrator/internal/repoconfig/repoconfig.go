// Package repoconfig reads .agent-orchestrator.yaml, in which the owners of a repository say how a
// change is checked and what may not be changed. It is always read from the commit the work starts
// from, never from what the agent made.
package repoconfig

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode"

	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/pathmatch"
)

const (
	// FileName is the file's place in the repository.
	FileName = ".agent-orchestrator.yaml"
	// MaxBytes bounds the file.
	MaxBytes = 64 << 10

	maxChecks        = 20
	maxRunBytes      = 4 << 10
	maxPatterns      = 100
	maxPatternBytes  = 256
	maxInstructions  = 20
	maxAttempts      = 5
	defaultAttempts  = 2
	defaultTimeout   = 10 * time.Minute
	minTimeout       = time.Second
	maxTimeout       = 30 * time.Minute
	checkNameMessage = "letters, digits, spaces, dots, _ and -, at most 50, starting with a letter or digit"
)

// A name is shown in the pull request.
var checkName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,49}$`)

// Config is the validated file.
type Config struct {
	Checks []Check
	// MaxFixAttempts is how often the agent may correct its work after a failed check.
	MaxFixAttempts int
	// Protected are the files a run may not change.
	Protected pathmatch.Set
	// Tests are the files whose change is pointed out in the pull request.
	Tests pathmatch.Set
	// Instructions are the files with what the owners tell agents, or nil for the usual ones.
	Instructions []string
	// Schedules is the work that begins by itself.
	Schedules []Schedule
	// Planning is the look for defects, or nil.
	Planning *Planning
	// SkipReview turns off the review of the change by a model. It is made unless the file says otherwise.
	SkipReview bool
	// Triage has a model say what comes first before a task is begun, and split what is too large for one pull request.
	Triage bool
	// Generated are the files that a command of the repository makes, or nil.
	Generated *Generated
	// AutoMerge has pull requests be merged without a person, if every condition holds.
	AutoMerge bool
}

// None is what holds for a repository without the file.
func None() Config {
	nothing, _ := pathmatch.CompileLoose(nil) // no pattern, so none that is not valid
	return Config{Protected: nothing, Tests: nothing}
}

// Check is one command that has to succeed.
type Check struct {
	Name    string
	Run     string
	Timeout time.Duration
	paths   pathmatch.Set
}

// AppliesTo reports whether one of the changed files calls for the check.
func (c Check) AppliesTo(changed []string) bool {
	if c.paths.Empty() {
		return true
	}
	for _, path := range changed {
		if c.paths.Match(path) {
			return true
		}
	}
	return false
}

type file struct {
	Checks []struct {
		Name    string    `yaml:"name"`
		Run     string    `yaml:"run"`
		Paths   *[]string `yaml:"paths"`
		Timeout string    `yaml:"timeout"`
	} `yaml:"checks"`
	MaxFixAttempts *int            `yaml:"maxFixAttempts"`
	ProtectedPaths []string        `yaml:"protectedPaths"`
	TestPaths      []string        `yaml:"testPaths"`
	Instructions   *[]string       `yaml:"instructions"`
	Schedules      []scheduleEntry `yaml:"schedules"`
	Planning       *planningEntry  `yaml:"planning"`
	Review         *bool           `yaml:"review"`
	Merge          *string         `yaml:"merge"`
	Generated      *generatedEntry `yaml:"generated"`
	Triage         bool            `yaml:"triage"`
}

// Parse reads the file. Everything it does not understand is an error: a check that is left out by
// mistake must not look like a repository without checks.
func Parse(data []byte) (Config, error) {
	config, err := parse(data)
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", FileName, err)
	}
	return config, nil
}

func parse(data []byte) (Config, error) {
	if len(data) > MaxBytes {
		return Config{}, fmt.Errorf("it is larger than %d bytes", MaxBytes)
	}
	var document yaml.Node
	documents := yaml.NewDecoder(bytes.NewReader(data))
	if err := documents.Decode(&document); errors.Is(err, io.EOF) {
		return Config{}, errors.New("it is empty")
	} else if err != nil {
		return Config{}, err
	}
	if err := documents.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return Config{}, errors.New("it must be one document")
	}
	if err := checkNode(&document); err != nil {
		return Config{}, err
	}
	var f file
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&f); err != nil {
		return Config{}, err
	}
	return f.validate()
}

// checkNode refuses, before anything is decoded, what the decoder would expand or report at great
// length: a few KB of aliases or of equal keys can take gigabytes.
func checkNode(node *yaml.Node) error {
	if node.Kind == yaml.AliasNode || node.Anchor != "" {
		return fmt.Errorf("line %d: anchors and aliases are not supported", node.Line)
	}
	// A key whose value is commented out, for example.
	if node.Kind == yaml.ScalarNode && node.ShortTag() == "!!null" {
		return fmt.Errorf("line %d: a value is missing", node.Line)
	}
	if node.Kind == yaml.MappingNode {
		seen := map[string]bool{}
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if key.Kind != yaml.ScalarNode || seen[key.Value] {
				return fmt.Errorf("line %d: a key is not a plain name, or is there twice", key.Line)
			}
			seen[key.Value] = true
		}
	}
	for _, child := range node.Content {
		if err := checkNode(child); err != nil {
			return err
		}
	}
	return nil
}

func (f file) validate() (Config, error) {
	config := Config{MaxFixAttempts: defaultAttempts}
	if f.MaxFixAttempts != nil {
		config.MaxFixAttempts = *f.MaxFixAttempts
	}
	config.SkipReview = f.Review != nil && !*f.Review
	config.Triage = f.Triage
	if f.Merge != nil {
		if *f.Merge != "auto" && *f.Merge != "manual" {
			return Config{}, errors.New("merge must be auto or manual")
		}
		config.AutoMerge = *f.Merge == "auto"
	}
	if config.MaxFixAttempts < 0 || config.MaxFixAttempts > maxAttempts {
		return Config{}, fmt.Errorf("maxFixAttempts must be from 0 to %d", maxAttempts)
	}
	if len(f.Checks) > maxChecks {
		return Config{}, fmt.Errorf("there may be at most %d checks", maxChecks)
	}
	names := map[string]bool{}
	for i, c := range f.Checks {
		if !checkName.MatchString(c.Name) || names[c.Name] {
			return Config{}, fmt.Errorf("check %d needs a name of its own: %s", i+1, checkNameMessage)
		}
		names[c.Name] = true
		if !isCommand(c.Run) {
			return Config{}, fmt.Errorf("check %q: run must be a command of at most %d bytes", c.Name, maxRunBytes)
		}
		timeout, err := readTimeout(c.Timeout)
		if err != nil {
			return Config{}, fmt.Errorf("check %q: %w", c.Name, err)
		}
		check := Check{Name: c.Name, Run: c.Run, Timeout: timeout}
		if c.Paths != nil {
			// An empty list would mean "always", which is hardly what its author wanted.
			if len(*c.Paths) == 0 {
				return Config{}, fmt.Errorf("check %q: paths is empty; leave it out to run the check always", c.Name)
			}
			paths, err := patterns(*c.Paths, pathmatch.Compile)
			if err != nil {
				return Config{}, fmt.Errorf("check %q: paths: %w", c.Name, err)
			}
			check.paths = paths
		}
		config.Checks = append(config.Checks, check)
	}
	var err error
	if config.Protected, err = patterns(f.ProtectedPaths, pathmatch.CompileLoose); err != nil {
		return Config{}, fmt.Errorf("protectedPaths: %w", err)
	}
	if config.Tests, err = patterns(f.TestPaths, pathmatch.CompileLoose); err != nil {
		return Config{}, fmt.Errorf("testPaths: %w", err)
	}
	if f.Instructions != nil {
		if err := checkInstructions(*f.Instructions); err != nil {
			return Config{}, fmt.Errorf("instructions: %w", err)
		}
		config.Instructions = *f.Instructions
	}
	if config.Schedules, err = readSchedules(f.Schedules); err != nil {
		return Config{}, err
	}
	if f.Planning != nil {
		if config.Planning, err = f.Planning.read(); err != nil {
			return Config{}, fmt.Errorf("planning: %w", err)
		}
	}
	if f.Generated != nil {
		if config.Generated, err = f.Generated.read(); err != nil {
			return Config{}, fmt.Errorf("generated: %w", err)
		}
	}
	return config, nil
}

// checkInstructions accepts names of files only. They are shown to the model and are also protected
// from changes, where a character of a pattern would keep a name from matching itself.
func checkInstructions(names []string) error {
	if len(names) == 0 {
		return errors.New("the list is empty; leave it out to use AGENTS.md or CLAUDE.md")
	}
	if len(names) > maxInstructions {
		return fmt.Errorf("there may be at most %d files", maxInstructions)
	}
	if _, err := patterns(names, pathmatch.CompileLoose); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, name := range names {
		switch {
		case strings.ContainsAny(name, "*?[]{}"):
			return fmt.Errorf("%q: patterns are not supported; name each file", name)
		case strings.HasSuffix(name, "/"):
			return fmt.Errorf("%q: it must be a file, not a directory", name)
		case strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }):
			return fmt.Errorf("%q: it has a character that cannot be seen", name)
		case seen[name]:
			return fmt.Errorf("%q is there twice", name)
		}
		seen[name] = true
	}
	return nil
}

func patterns(list []string, compile func([]string) (pathmatch.Set, error)) (pathmatch.Set, error) {
	if len(list) > maxPatterns {
		return pathmatch.Set{}, fmt.Errorf("there may be at most %d patterns", maxPatterns)
	}
	for _, pattern := range list {
		if len(pattern) > maxPatternBytes {
			return pathmatch.Set{}, fmt.Errorf("a pattern may have at most %d bytes", maxPatternBytes)
		}
	}
	return compile(list)
}
