package workspace

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalidArgument wraps every input-validation failure.
	ErrInvalidArgument = errors.New("workspace: invalid argument")
	// ErrNotFound means the workspace does not exist in the environment. It is also returned when
	// the environment belongs to another project, so ids do not leak.
	ErrNotFound = errors.New("workspace: workspace not found")
	// ErrDuplicateName means another workspace in the environment already has the name.
	ErrDuplicateName = errors.New("workspace: name already in use in the environment")
	// ErrLimitExceeded means the Project has as many workspaces as it may.
	ErrLimitExceeded = errors.New("workspace: project limit exceeded")
	// ErrNotReady means the workspace cannot run anything now.
	ErrNotReady = errors.New("workspace: the workspace is not available")
	// ErrFileNotFound means ReadFile was asked for something that is not a file.
	ErrFileNotFound = errors.New("workspace: no such file")
	// ErrExecNotFound means GetExec was given an exec_id the workspace has nothing for.
	ErrExecNotFound = errors.New("workspace: no such command")
	// ErrFileTooLarge means a file is over MaxFileBytes.
	ErrFileTooLarge = errors.New("workspace: the file is too large to read at once; read part of it with ExecCommand (head, tail)")
	// ErrFileOperation means the workspace refused to write or read a file (a directory, a full
	// disk, no permission).
	ErrFileOperation = errors.New("workspace: file operation failed")
	// ErrTransfer means the content did not arrive whole; sending it again is safe.
	ErrTransfer = errors.New("workspace: the file content did not arrive intact, try again")
)

func invalidArgument(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidArgument, fmt.Sprintf(format, args...))
}
