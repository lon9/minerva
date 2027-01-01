package application

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalidArgument wraps every input-validation failure.
	ErrInvalidArgument = errors.New("application: invalid argument")
	// ErrApplicationNotFound means the application does not exist in the environment. It is
	// also returned when the environment belongs to another project, so ids do not leak.
	ErrApplicationNotFound = errors.New("application: application not found")
	// ErrJobNotFound means the job does not exist in the environment. It is also returned
	// when the environment belongs to another project, so ids do not leak.
	ErrJobNotFound = errors.New("application: job not found")
	// ErrVolumeNotFound means the Volume does not exist in the environment. It is also returned
	// when the environment belongs to another project, so ids do not leak.
	ErrVolumeNotFound = errors.New("application: volume not found")
	// ErrVolumeProtected means DeleteVolume was refused because deletion protection is on.
	ErrVolumeProtected = errors.New("application: volume has deletion protection; turn it off first")
	// ErrVolumeInUse means an Application or Job still mounts the Volume, or a mount conflicts
	// with another workload that holds the same ReadWriteOnce Volume.
	ErrVolumeInUse = errors.New("application: volume is in use")
	// ErrRWXNotEnabled means the Volume asked for ReadWriteMany but the platform has no RWX
	// StorageClass configured (ADR-0176).
	ErrRWXNotEnabled = errors.New("application: ReadWriteMany volumes are not enabled on this platform")
	// ErrVolumeQuotaExceeded means the Environment or Project has no room for the Volume.
	ErrVolumeQuotaExceeded = errors.New("application: volume capacity limit reached")
	// ErrBuildNotFound means the build a Job refers to does not exist in the environment.
	ErrBuildNotFound = errors.New("application: build not found")
	// ErrBuildNotSucceeded means the build has no image to run yet (or ever).
	ErrBuildNotSucceeded = errors.New("application: build has not succeeded")
	// ErrTooManyRuns means the Job already has as many run requests waiting, or runs
	// still going, as one Job may have. The caller should wait for some to finish.
	ErrTooManyRuns = errors.New("application: too many runs of the job are pending or active")
	// ErrGitCredentialNotFound means the Git credential does not exist in the environment. It
	// is also returned when the environment belongs to another project, so ids do not leak.
	ErrGitCredentialNotFound = errors.New("application: git credential not found")
	// ErrGitCredentialInUse means an Application's auto_build or a retained Build still
	// refers to the Git credential, so deleting it would break them.
	ErrGitCredentialInUse = errors.New("application: git credential is still in use")
	// ErrTooManyGitCredentials means the environment already holds as many Git credentials
	// as one environment may.
	ErrTooManyGitCredentials = errors.New("application: too many git credentials in the environment")
	// ErrNameTaken means another Application or Function in the environment already uses the name.
	ErrNameTaken = errors.New("application: name already in use in the environment")
	// ErrProjectNotActive means Project Service refused the quota reservation because the
	// Project is not active (e.g. DELETE_REQUESTED), so nothing may be created in it.
	ErrProjectNotActive = errors.New("application: the project is not active (it may be pending deletion); run `project undelete` to restore it")
	// ErrQuotaExceeded means the Project's workload cluster has no capacity left
	// for another Application (ADR-0097). It is not the Project's own limit: other
	// Projects on the cluster may have used the room up.
	ErrQuotaExceeded = errors.New("application: the workload cluster has no capacity for another application")
	// ErrConflict means a concurrent writer changed the application; the caller may retry.
	ErrConflict = errors.New("application: concurrent modification; read it again, then retry")
	// ErrEnvironmentProjectMismatch means an Environment CRD belongs to a different
	// project than the one named in the request; it is never deleted on that request.
	ErrEnvironmentProjectMismatch = errors.New("application: environment CRD belongs to a different project")
	// ErrEnvironmentHasProtectedDatabase means the Environment still holds a Database with
	// deletion protection. Deleting the Environment would take it down with the Namespace,
	// bypassing the check Database Service makes in DeleteDatabase.
	ErrEnvironmentHasProtectedDatabase = errors.New("application: environment holds a database with deletion protection")
	// ErrEnvironmentHasProtectedVolume means the Environment still holds a Volume with deletion
	// protection, and deleting the Namespace would destroy its data (ADR-0176).
	ErrEnvironmentHasProtectedVolume = errors.New("application: environment holds a volume with deletion protection")
)

func invalidArgument(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidArgument, fmt.Sprintf(format, args...))
}

// GitHub App errors (ADR-0121).
var (
	// ErrGitHubNotConfigured means this deployment has no GitHub App registered.
	ErrGitHubNotConfigured = errors.New("application: GitHub App is not configured on this deployment")
	// ErrGitHubStateInvalid means the installation state is forged, expired, or was issued to
	// another principal or Project.
	ErrGitHubStateInvalid = fmt.Errorf("%w: the GitHub installation state is invalid or expired", ErrInvalidArgument)
	// ErrGitHubInstallationForbidden means GitHub does not show the installation among those the
	// authorizing user can access, so it is not linked.
	ErrGitHubInstallationForbidden = errors.New("application: the GitHub user cannot access this installation")
	// ErrGitHubInstallationTaken means the installation is already linked to a Project. It does
	// not say which one.
	ErrGitHubInstallationTaken = errors.New("application: this GitHub installation is already linked to a project")
	// ErrGitHubInstallationNotFound means the installation is not linked to the Project. It is
	// also returned for one linked to another Project, so ids do not leak.
	ErrGitHubInstallationNotFound = errors.New("application: GitHub installation not found in the project")
	// ErrGitHubInstallationInUse means a GITHUB_APP Git credential still uses the installation.
	ErrGitHubInstallationInUse = errors.New("application: a git credential still uses this GitHub installation")
	// ErrGitHubInstallationUnavailable means the installation is suspended, uninstalled, or no
	// longer reaches the repository. Retrying does not help until it is fixed on GitHub.
	ErrGitHubInstallationUnavailable = errors.New("application: the GitHub installation or repository is unavailable")
	// ErrGitHubTemporarilyUnavailable means GitHub could not be reached or answered with an
	// error; the call is safe to retry.
	ErrGitHubTemporarilyUnavailable = errors.New("application: GitHub is temporarily unavailable")
)
