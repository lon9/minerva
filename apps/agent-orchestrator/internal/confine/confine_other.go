//go:build !linux

package confine

import (
	"context"
	"errors"
	"os/exec"
)

// Command fails: only Linux has the namespaces it needs.
func Command(context.Context, Spec, ...string) (*exec.Cmd, error) {
	return nil, errors.New("a program can be confined on Linux only")
}

// Main does nothing, as Command starts nothing.
func Main() {}
