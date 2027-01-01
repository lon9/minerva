package build

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalidArgument wraps every input-validation failure.
	ErrInvalidArgument = errors.New("build: invalid argument")
	// ErrEnvironmentNotFound means the environment does not exist in the project. It is also
	// returned when the Environment CRD belongs to another project, so ids do not leak.
	ErrEnvironmentNotFound = errors.New("build: environment not found")
	// ErrApplicationNotFound means the referenced application does not exist in the environment.
	ErrApplicationNotFound = errors.New("build: application not found")
	// ErrGitCredentialNotFound means the Build's source.git.credential_ref names a GitCredential
	// that does not exist in the environment.
	ErrGitCredentialNotFound = errors.New("build: git credential not found")
	// ErrBuildNotFound means the build does not exist in the environment. It is also returned
	// when the environment belongs to another project.
	ErrBuildNotFound = errors.New("build: build not found")
	// ErrBuildQueueFull means the environment already holds its maximum of queued plus
	// running builds (ADR-0083); the caller may retry once some finish.
	ErrBuildQueueFull = errors.New("build: too many queued or running builds in this environment")
	// ErrBuildFinished means the Build already succeeded or failed, so it can no longer be cancelled.
	ErrBuildFinished = errors.New("build: build has already finished")
	// ErrLogNotFound means the build's log is not in the log bucket: it was never
	// archived (still running, no Pod, archiving off or failing) or was already deleted.
	ErrLogNotFound = errors.New("build: build log is not available")
	// ErrLogsDisabled means this process has no log bucket configured, so no log can be served.
	ErrLogsDisabled = errors.New("build: log retrieval is not enabled")
	// ErrLogStoreUnavailable means the log bucket could not be reached or did not answer within
	// the read timeout. The caller may retry.
	ErrLogStoreUnavailable = errors.New("build: log storage is unreachable")
)

// NamespaceNotReadyError means the Orchestrator has not yet created the
// Environment's Namespace, so a Build cannot be written. The caller should
// retry (UNAVAILABLE); Reason/Message come from the Environment CRD's
// NamespaceReady condition.
type NamespaceNotReadyError struct {
	Reason  string
	Message string
}

func (e *NamespaceNotReadyError) Error() string {
	return fmt.Sprintf("build: environment namespace is not ready: %s: %s", e.Reason, e.Message)
}

func invalidArgument(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidArgument, fmt.Sprintf(format, args...))
}
