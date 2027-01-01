package database

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalidArgument wraps every input-validation failure.
	ErrInvalidArgument = errors.New("database: invalid argument")
	// ErrDatabaseNotFound means the Database does not exist in the environment. It is also
	// returned when the environment belongs to another project, so ids do not leak.
	ErrDatabaseNotFound = errors.New("database: database not found")
	// ErrDeletionProtected means DeleteDatabase was refused because deletion protection is on.
	// The owner turns it off with UpdateDatabase first.
	ErrDeletionProtected = errors.New("database: deletion protection is on")
	// ErrEnvironmentHasProtectedDatabase means an Environment was refused deletion because a
	// Database in it has deletion protection on. The owner turns it off first.
	ErrEnvironmentHasProtectedDatabase = errors.New("database: environment holds a database with deletion protection")
	// ErrDatabaseDeleting means the Database is already being deleted, so it can no longer be
	// changed.
	ErrDatabaseDeleting = errors.New("database: database is being deleted")
	// ErrDuplicateName means another Database in the environment already has the name.
	ErrDuplicateName = errors.New("database: name already in use in the environment")
	// ErrProjectNotActive means Project Service refused the quota reservation because the
	// Project is not active (e.g. DELETE_REQUESTED), so nothing may be created in it.
	ErrProjectNotActive = errors.New("database: the project is not active (it may be pending deletion); run `project undelete` to restore it")
	// ErrQuotaExceeded means the Project's workload cluster has no capacity left for another
	// Database (ADR-0097).
	ErrQuotaExceeded = errors.New("database: the workload cluster has no capacity for another database")
	// ErrLimitExceeded means the change would take the Project over its Database count, total
	// storage or high-availability limit (database-service-design.md 1章).
	ErrLimitExceeded = errors.New("database: project limit exceeded")
	// ErrStorageNotExpandable means the cluster's StorageClass cannot grow volumes in place.
	ErrStorageNotExpandable = errors.New("database: the storage class does not allow volume expansion")
	// ErrBackupRequired means a major-version upgrade was refused because the Database has no
	// successful base backup to restore from if the upgrade fails (database-service-design.md 7.3).
	ErrBackupRequired = errors.New("database: a successful backup is required before a major version upgrade")
	// ErrCredentialsUnavailable means the Database has no endpoint, or CNPG has not created its
	// credential or CA Secrets yet (it is still provisioning). The caller retries later.
	ErrCredentialsUnavailable = errors.New("database: connection credentials are not available yet")
	// ErrBackupInProgress means a backup of the Database has not finished, so another one is not
	// started.
	ErrBackupInProgress = errors.New("database: a backup is already in progress")
	// ErrBackupNotConfigured means the Database's cluster does not archive to the backup store:
	// the Orchestrator declares the Barman Cloud plugin only where
	// PLATFORM_DATABASE_BACKUP_OBJECT_STORE is set, and CNPG fails a Backup of a cluster
	// without it after the fact.
	ErrBackupNotConfigured = errors.New("database: backups are not configured for this database")
	// ErrDatabaseStopped means the operation needs a running Database: a hibernated cluster has
	// nothing to back up.
	ErrDatabaseStopped = errors.New("database: the database is stopped")
	// ErrNoRecoveryPoint means the Database to restore from has not completed a backup yet.
	ErrNoRecoveryPoint = errors.New("database: the database has no backup to restore from yet")
	// ErrUsageUnavailable means GetUsage has no metrics backend to ask, or the backend did not
	// answer. The caller retries later.
	ErrUsageUnavailable = errors.New("database: usage metrics are not available")
	// ErrConflict means a concurrent writer changed the Database; the caller may retry.
	ErrConflict = errors.New("database: concurrent modification; read it again, then retry")
)

func invalidArgument(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidArgument, fmt.Sprintf(format, args...))
}

func limitExceeded(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrLimitExceeded, fmt.Sprintf(format, args...))
}
