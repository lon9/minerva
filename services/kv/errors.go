package kv

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalidArgument wraps every input-validation failure.
	ErrInvalidArgument = errors.New("kv: invalid argument")
	// ErrKVStoreNotFound means the KVStore does not exist in the environment. It is also
	// returned when the environment belongs to another project, so ids do not leak.
	ErrKVStoreNotFound = errors.New("kv: kvstore not found")
	// ErrKVStoreDeleting means the KVStore is being deleted, so it can no longer be changed.
	ErrKVStoreDeleting = errors.New("kv: kvstore is being deleted")
	// ErrDuplicateName means another KVStore in the environment already has the name.
	ErrDuplicateName = errors.New("kv: name already in use in the environment")
	// ErrProjectNotActive means Project Service refused the quota reservation because the
	// Project is not active (e.g. DELETE_REQUESTED).
	ErrProjectNotActive = errors.New("kv: the project is not active (it may be pending deletion); run `project undelete` to restore it")
	// ErrQuotaExceeded means the Project's workload cluster has no capacity left (ADR-0097).
	ErrQuotaExceeded = errors.New("kv: the workload cluster has no capacity for another kvstore")
	// ErrLimitExceeded means the change would take the Project over its KVStore count or total
	// memory limit.
	ErrLimitExceeded = errors.New("kv: project limit exceeded")
	// ErrCredentialsUnavailable means the KVStore's Secrets do not exist yet (or are unusable), so
	// there is nothing to read or rotate.
	ErrCredentialsUnavailable = errors.New("kv: connection credentials are not available yet")
	// ErrConflict means a concurrent writer changed the KVStore; the caller may retry.
	ErrConflict = errors.New("kv: concurrent modification; read it again, then retry")
)

func invalidArgument(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidArgument, fmt.Sprintf(format, args...))
}

func limitExceeded(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrLimitExceeded, fmt.Sprintf(format, args...))
}
