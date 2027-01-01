package config

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalidArgument wraps every input-validation failure.
	ErrInvalidArgument = errors.New("config: invalid argument")
	// ErrConfigRevisionNotFound means the revision does not exist in the environment. It is
	// also returned when the environment belongs to another project, so ids do not leak.
	ErrConfigRevisionNotFound = errors.New("config: config revision not found")
	// ErrConfigRevisionInUse means a Release still references the revision.
	ErrConfigRevisionInUse = errors.New("config: config revision is referenced by a release")
	// ErrConflict means a concurrent writer created the same revision; the caller may retry.
	ErrConflict = errors.New("config: concurrent modification; read it again, then retry")
	// ErrSecretExists is a SecretStore's answer to a Put on a name that is taken. Secrets are
	// immutable, so a Put never overwrites.
	ErrSecretExists = errors.New("config: secret already exists")

	// The next five report why a secretRef could not be read from the Secret Service. None
	// carries the upstream error's text.

	// ErrSecretAccessDenied means the caller may not read the referenced secret.
	ErrSecretAccessDenied = errors.New("config: secret.versions.access is required to use secret_refs")
	// ErrSecretUnauthenticated means the caller's token was not accepted.
	ErrSecretUnauthenticated = errors.New("config: the secret service did not accept the caller's token")
	// ErrSecretVersionUnavailable means the version is disabled or destroyed.
	ErrSecretVersionUnavailable = errors.New("config: secret version cannot be read")
	// ErrSecretRateLimited means the caller reads secrets too fast; retryable.
	ErrSecretRateLimited = errors.New("config: secret reads are rate limited")
	// ErrSecretServiceUnavailable means the Secret Service is not configured or not reachable.
	ErrSecretServiceUnavailable = errors.New("config: secret service is unavailable")
)

func invalidArgument(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidArgument, fmt.Sprintf(format, args...))
}
