package release

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalidArgument wraps every input-validation failure.
	ErrInvalidArgument = errors.New("release: invalid argument")
	// ErrEnvironmentNotFound means the environment does not exist in the project. It is also
	// returned when the Environment CRD belongs to another project, so ids do not leak.
	ErrEnvironmentNotFound = errors.New("release: environment not found")
	// ErrApplicationNotFound means the referenced application does not exist in the environment.
	ErrApplicationNotFound = errors.New("release: application not found")
	// ErrBuildNotFound means the referenced build does not exist in the environment.
	ErrBuildNotFound = errors.New("release: build not found")
	// ErrReleaseNotFound means the release does not exist in the environment. It is also returned
	// when the environment belongs to another project.
	ErrReleaseNotFound = errors.New("release: release not found")
	// ErrBuildNotSucceeded means the Build has no image to run yet (or ever).
	ErrBuildNotSucceeded = errors.New("release: build has not succeeded")
	// ErrReleaseNotPromotable means the Release has already been active or has failed.
	ErrReleaseNotPromotable = errors.New("release: release cannot be promoted")
	// ErrReleaseNotRollbackable means the Release was never active, so there is nothing to return to.
	ErrReleaseNotRollbackable = errors.New("release: release cannot be rolled back to")
	// ErrRolloutInProgress means another Release of the Application is still rolling out. A
	// rollback skips canary analysis, which would also let that unfinished rollout through unchecked.
	ErrRolloutInProgress = errors.New("release: another rollout is in progress")
)

// NamespaceNotReadyError means the Orchestrator has not yet created the
// Environment's Namespace, so a Release cannot be written. The caller should
// retry (UNAVAILABLE); Reason/Message come from the Environment CRD's
// NamespaceReady condition.
type NamespaceNotReadyError struct {
	Reason  string
	Message string
}

func (e *NamespaceNotReadyError) Error() string {
	return fmt.Sprintf("release: environment namespace is not ready: %s: %s", e.Reason, e.Message)
}

func invalidArgument(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidArgument, fmt.Sprintf(format, args...))
}
