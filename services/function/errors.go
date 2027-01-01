package function

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalidArgument wraps every input-validation failure.
	ErrInvalidArgument = errors.New("function: invalid argument")
	// ErrFunctionNotFound means the function does not exist in the environment. It is
	// also returned when the environment belongs to another project, so ids do not leak.
	ErrFunctionNotFound = errors.New("function: function not found")
	// ErrVersionNotFound means the function version does not exist in the environment,
	// with the same id-hiding rule as ErrFunctionNotFound.
	ErrVersionNotFound = errors.New("function: function version not found")
	// ErrBuildNotFound means the build a version refers to does not exist in the environment.
	ErrBuildNotFound = errors.New("function: build not found")
	// ErrBuildNotSucceeded means the build has no image to run yet (or ever).
	ErrBuildNotSucceeded = errors.New("function: build has not succeeded")
	// ErrNoInlineSource means there is no inline source to show: the Function has
	// no active version, or the version was not built from inline files (ADR-0114).
	ErrNoInlineSource = errors.New("function: no inline source")
	// ErrNameTaken means a Function or Application in the environment already uses the name.
	ErrNameTaken = errors.New("function: name already in use in the environment")
	// ErrProjectNotActive means Project Service refused the quota reservation because the
	// Project is not active (e.g. DELETE_REQUESTED), so nothing may be created in it.
	ErrProjectNotActive = errors.New("function: the project is not active (it may be pending deletion); run `project undelete` to restore it")
	// ErrQuotaExceeded means the Project's workload cluster has no capacity left
	// for another Function (ADR-0097).
	ErrQuotaExceeded = errors.New("function: the workload cluster has no capacity for another function")
	// ErrConflict means a concurrent writer changed the function; the caller may retry.
	ErrConflict = errors.New("function: concurrent modification; read it again, then retry")
	// ErrNotImplemented means the operation exists in the API but is not built yet.
	ErrNotImplemented = errors.New("function: not implemented")
)

func invalidArgument(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidArgument, fmt.Sprintf(format, args...))
}
