package repoconfig

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/pathmatch"
)

// Generated are files that the repository's own command makes from its other files. Those of a change
// that the command makes again, byte for byte, are neither reviewed nor counted toward what may be
// merged without a person. The command must run nothing that the agent can change.
type Generated struct {
	// Paths are the patterns of the files.
	Paths []string
	// Run makes the files, from the top of the repository.
	Run     string
	Timeout time.Duration
	paths   pathmatch.Set
}

// Matches says whether the file is one that the command is said to make.
func (g Generated) Matches(path string) bool { return g.paths.Match(path) }

type generatedEntry struct {
	Paths   []string `yaml:"paths"`
	Run     string   `yaml:"run"`
	Timeout string   `yaml:"timeout"`
}

func (e generatedEntry) read() (*Generated, error) {
	if len(e.Paths) == 0 {
		return nil, errors.New("paths must name the files the command makes")
	}
	// Not loose: what matches is looked at less, so no more should match than is written.
	paths, err := patterns(e.Paths, pathmatch.Compile)
	if err != nil {
		return nil, fmt.Errorf("paths: %w", err)
	}
	if !isCommand(e.Run) {
		return nil, fmt.Errorf("run must be a command of at most %d bytes", maxRunBytes)
	}
	timeout, err := readTimeout(e.Timeout)
	if err != nil {
		return nil, err
	}
	return &Generated{Paths: e.Paths, Run: e.Run, Timeout: timeout, paths: paths}, nil
}

func isCommand(line string) bool {
	return strings.TrimSpace(line) != "" && len(line) <= maxRunBytes && !strings.ContainsRune(line, 0)
}

// readTimeout is how long a command may take.
func readTimeout(text string) (time.Duration, error) {
	if text == "" {
		return defaultTimeout, nil
	}
	timeout, err := time.ParseDuration(text)
	if err != nil || timeout < minTimeout || timeout > maxTimeout {
		return 0, fmt.Errorf("timeout must be from %s to %s, such as 10m", minTimeout, maxTimeout)
	}
	return timeout, nil
}
