# Package application

```go
import "github.com/lon9/minerva/sdk/go/application"
```

Package application wraps the generated ApplicationService, JobService,
VolumeService and GitCredentialService and GitHubAppService gRPC stubs
(docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client:
no confirmation prompts, no output formatting, just proto-faithful methods
plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
(cli/pkg/application) is the only place that layer of judgment belongs. It never
talks to ApplicationPlatformService (internal-only, no CLI/SDK surface).

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.Application field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface, opts ...Option) *Client
```

NewClient builds an application.Client on top of an already-dialed
connection (paas.Client.Conn(), which has auth/interceptor plumbing already
wired - design doc 3-4 章). Callers never construct the generated stub client
themselves.

### `Client.CompleteGitHubInstallation`

```go
func (c *Client) CompleteGitHubInstallation(ctx context.Context, req *applicationv1.CompleteGitHubInstallationRequest) (*applicationv1.GitHubInstallation, error)
```

CompleteGitHubInstallation links the installation GitHub redirected back
with to the Project. The parameters are the redirect's installation_id,
code and state, unchanged.

### `Client.CreateApplication`

```go
func (c *Client) CreateApplication(ctx context.Context, req *applicationv1.CreateApplicationRequest) (*applicationv1.Application, error)
```

CreateApplication creates an Application in the Environment named by req.
It retries UNAVAILABLE (Namespace not created yet) up to the configured
attempts, then returns the last error.

### `Client.CreateGitCredential`

```go
func (c *Client) CreateGitCredential(ctx context.Context, req *applicationv1.CreateGitCredentialRequest) (*applicationv1.GitCredential, error)
```

CreateGitCredential registers a Git credential in the Environment named by
req. Like CreateApplication it retries UNAVAILABLE (Namespace not created
yet). The secret values are write-only: no method returns them.

### `Client.CreateJob`

```go
func (c *Client) CreateJob(ctx context.Context, req *applicationv1.CreateJobRequest) (*applicationv1.Job, error)
```

CreateJob creates a Job in the Environment named by req. Like
CreateApplication it retries UNAVAILABLE (Namespace not created yet).

### `Client.CreateVolume`

```go
func (c *Client) CreateVolume(ctx context.Context, req *applicationv1.CreateVolumeRequest) (*applicationv1.Volume, error)
```

CreateVolume creates a Volume in the Environment named by req. Like
CreateApplication it retries UNAVAILABLE (Namespace not created yet).

### `Client.DeleteApplication`

```go
func (c *Client) DeleteApplication(ctx context.Context, projectID, environmentID, applicationID string) error
```

DeleteApplication permanently deletes the Application.

### `Client.DeleteGitCredential`

```go
func (c *Client) DeleteGitCredential(ctx context.Context, projectID, environmentID, gitCredentialID string) error
```

DeleteGitCredential permanently deletes the credential and its secret
values.

### `Client.DeleteGitHubInstallation`

```go
func (c *Client) DeleteGitHubInstallation(ctx context.Context, projectID string, installationID int64) error
```

DeleteGitHubInstallation unlinks the installation from the Project.
The installation itself stays on GitHub.

### `Client.DeleteJob`

```go
func (c *Client) DeleteJob(ctx context.Context, projectID, environmentID, jobID string) error
```

DeleteJob permanently deletes the Job.

### `Client.DeleteVolume`

```go
func (c *Client) DeleteVolume(ctx context.Context, projectID, environmentID, volumeID string) error
```

DeleteVolume permanently deletes the Volume and the data on it.

### `Client.GetApplication`

```go
func (c *Client) GetApplication(ctx context.Context, projectID, environmentID, applicationID string) (*applicationv1.Application, error)
```

GetApplication returns the Application identified by applicationID.

### `Client.GetAutoActivate`

```go
func (c *Client) GetAutoActivate(ctx context.Context, projectID, environmentID string) (bool, error)
```

GetAutoActivate returns whether automatic activation of Git-push Releases is
on for an Environment. Off is the default.

### `Client.GetGitCredential`

```go
func (c *Client) GetGitCredential(ctx context.Context, projectID, environmentID, gitCredentialID string) (*applicationv1.GitCredential, error)
```

GetGitCredential returns the metadata of the credential identified by
gitCredentialID.

### `Client.GetGitHubInstallURL`

```go
func (c *Client) GetGitHubInstallURL(ctx context.Context, projectID string) (string, error)
```

GetGitHubInstallURL returns the GitHub URL where a user installs the
platform's GitHub App for the Project. The state it carries is bound to the
calling principal and expires after 10 minutes.

### `Client.GetJob`

```go
func (c *Client) GetJob(ctx context.Context, projectID, environmentID, jobID string) (*applicationv1.Job, error)
```

GetJob returns the Job identified by jobID.

### `Client.GetVolume`

```go
func (c *Client) GetVolume(ctx context.Context, projectID, environmentID, volumeID string) (*applicationv1.Volume, error)
```

GetVolume returns the Volume identified by volumeID.

### `Client.ListApplications`

```go
func (c *Client) ListApplications(ctx context.Context, projectID, environmentID string) iter.Seq2[*applicationv1.Application, error]
```

ListApplications lazily iterates every Application in the Environment.

### `Client.ListGitCredentials`

```go
func (c *Client) ListGitCredentials(ctx context.Context, projectID, environmentID string) iter.Seq2[*applicationv1.GitCredential, error]
```

ListGitCredentials lazily iterates every Git credential in the Environment.

### `Client.ListGitHubInstallations`

```go
func (c *Client) ListGitHubInstallations(ctx context.Context, projectID string) ([]*applicationv1.GitHubInstallation, error)
```

ListGitHubInstallations returns the installations linked to the Project.

### `Client.ListGitHubRepositories`

```go
func (c *Client) ListGitHubRepositories(ctx context.Context, projectID string, installationID int64) ([]*applicationv1.GitHubRepository, error)
```

ListGitHubRepositories returns the repositories a linked installation can
reach.

### `Client.ListJobRuns`

```go
func (c *Client) ListJobRuns(ctx context.Context, projectID, environmentID, jobID string) ([]*applicationv1.JobRun, error)
```

ListJobRuns returns the Job's recent runs, newest first.

### `Client.ListJobs`

```go
func (c *Client) ListJobs(ctx context.Context, projectID, environmentID string) iter.Seq2[*applicationv1.Job, error]
```

ListJobs lazily iterates every Job in the Environment.

### `Client.ListVolumes`

```go
func (c *Client) ListVolumes(ctx context.Context, projectID, environmentID string) iter.Seq2[*applicationv1.Volume, error]
```

ListVolumes lazily iterates every Volume in the Environment.

### `Client.ResumeApplication`

```go
func (c *Client) ResumeApplication(ctx context.Context, projectID, environmentID, applicationID string) (*applicationv1.Application, error)
```

ResumeApplication restarts a suspended Application.

### `Client.RotateWebhookSecret`

```go
func (c *Client) RotateWebhookSecret(ctx context.Context, projectID, environmentID, applicationID string) (*applicationv1.RotateWebhookSecretResponse, error)
```

RotateWebhookSecret generates a new webhook secret for the Application,
replacing any previous one, which stops verifying at once. The secret is
only in this response and cannot be read again.

### `Client.RunJob`

```go
func (c *Client) RunJob(ctx context.Context, projectID, environmentID, jobID string, opts ...RunJobOption) (string, error)
```

RunJob requests one run of the Job now and returns the run's name. The run
starts asynchronously; follow it with ListJobRuns.

### `Client.SetAutoActivate`

```go
func (c *Client) SetAutoActivate(ctx context.Context, projectID, environmentID string, enabled bool) (bool, error)
```

SetAutoActivate turns automatic activation of Git-push Releases on or off
for an Environment and returns the stored value.

### `Client.SuspendApplication`

```go
func (c *Client) SuspendApplication(ctx context.Context, projectID, environmentID, applicationID string) (*applicationv1.Application, error)
```

SuspendApplication stops the Application's Pods (ADR-0086) while keeping its
configuration; ResumeApplication restarts it.

### `Client.UpdateApplication`

```go
func (c *Client) UpdateApplication(ctx context.Context, req *applicationv1.UpdateApplicationRequest) (*applicationv1.Application, error)
```

UpdateApplication changes the fields of req.Resource named in req.UpdateMask
(display_name, scaling, resources, auto_build, access_auth); every other
field keeps its current value. name and kind are immutable. A non-empty
req.Resource.Etag makes the call fail with Aborted when the Application
changed since that version was read.

### `Client.UpdateJob`

```go
func (c *Client) UpdateJob(ctx context.Context, req *applicationv1.UpdateJobRequest) (*applicationv1.Job, error)
```

UpdateJob changes only the fields named in req.UpdateMask, taken from
req.Resource.

### `Client.UpdateVolume`

```go
func (c *Client) UpdateVolume(ctx context.Context, req *applicationv1.UpdateVolumeRequest) (*applicationv1.Volume, error)
```

UpdateVolume changes only the fields named in req.UpdateMask, taken from
req.Resource.

### `Client.WaitApplication`

```go
func (c *Client) WaitApplication(ctx context.Context, projectID, environmentID, applicationID string, interval time.Duration) (*applicationv1.Application, error)
```

WaitApplication polls GetApplication every interval (poll.DefaultInterval
when zero) until the Application is settled or blocked on the user.
One without an active Release settles as STOPPED. It is returned without an
error even when it FAILED. It stops with ctx's error if ctx ends first.

### `Client.WaitJob`

```go
func (c *Client) WaitJob(ctx context.Context, projectID, environmentID, jobID string, interval time.Duration) (*applicationv1.Job, error)
```

WaitJob polls GetJob like WaitApplication until the Job is settled or
blocked, which includes a missing Config or image.

### `Client.WaitVolume`

```go
func (c *Client) WaitVolume(ctx context.Context, projectID, environmentID, volumeID string, interval time.Duration) (*applicationv1.Volume, error)
```

WaitVolume polls GetVolume until the Volume is settled or blocked, or waits
for the first Application or Job to use it (WaitingForFirstConsumer).

### `Client.WaitVolumeDeleted`

```go
func (c *Client) WaitVolumeDeleted(ctx context.Context, projectID, environmentID, volumeID string, interval time.Duration) error
```

WaitVolumeDeleted waits until the Volume is gone, and fails when its
deletion is blocked.

### `Option`

```go
type Option func(*Client)
```

Option customizes a Client.

### `WithCreateRetry`

```go
func WithCreateRetry(attempts int, backoff time.Duration) Option
```

WithCreateRetry sets how many times CreateApplication is attempted in total
(attempts >= 1) and the fixed delay between attempts when the server answers
UNAVAILABLE.

### `RunJobOption`

```go
type RunJobOption func(*applicationv1.RunJobRequest)
```

RunJobOption customises RunJob.

### `WithRunRequestID`

```go
func WithRunRequestID(id string) RunJobOption
```

WithRunRequestID makes RunJob safe to retry: a repeat with the same id
returns the run of the first call instead of starting another (at most 128
characters).

