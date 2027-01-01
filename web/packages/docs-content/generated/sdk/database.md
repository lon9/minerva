# Package database

```go
import "github.com/lon9/minerva/sdk/go/database"
```

Package database wraps the generated DatabaseService gRPC stub
(docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client:
no confirmation prompts, no output formatting, just proto-faithful methods
plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
(cli/pkg/database) is the only place that layer of judgment belongs. It never
talks to DatabasePlatformAdminService (Operator or trusted system service,
no tenant SDK).

## Functions

### `ResourceStatus`

```go
func ResourceStatus(d *databasev1.Database) *commonv1.ResourceStatus
```

ResourceStatus returns the Database's status as the common ResourceStatus,
so the one terminal-state rule in sdk/go/status (ADR-0136) applies to it.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.Database field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface, opts ...Option) *Client
```

NewClient builds a database.Client on top of an already-dialed connection
(paas.Client.Conn(), which has auth/interceptor plumbing already wired
- design doc 3-4 章). Callers never construct the generated stub client
themselves.

### `Client.CreateDatabase`

```go
func (c *Client) CreateDatabase(ctx context.Context, req *databasev1.CreateDatabaseRequest) (*databasev1.Database, error)
```

CreateDatabase creates a Database in the Environment named by req. It
retries while the server answers UNAVAILABLE (the Environment's Namespace is
not there yet) up to the configured attempts, then returns the last error.
Provisioning continues after it returns: follow it with GetDatabase.

### `Client.DeleteDatabase`

```go
func (c *Client) DeleteDatabase(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.DeleteDatabaseResponse, error)
```

DeleteDatabase permanently deletes the Database with its data. The response
names the ConfigRevisions whose database_refs pointed at it.

### `Client.GetConnectionInfo`

```go
func (c *Client) GetConnectionInfo(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.ConnectionInfo, error)
```

GetConnectionInfo returns how to reach the Database, without the password.

### `Client.GetDatabase`

```go
func (c *Client) GetDatabase(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.Database, error)
```

GetDatabase returns the Database identified by databaseID.

### `Client.GetLimits`

```go
func (c *Client) GetLimits(ctx context.Context, projectID string) ([]*commonv1.ResourceLimit, error)
```

GetLimits returns the Project's Database count and total storage (GB) limits
with how much of each is used.

### `Client.GetUsage`

```go
func (c *Client) GetUsage(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.DatabaseUsage, error)
```

GetUsage reports the Database's storage and connection use.

### `Client.ListBackups`

```go
func (c *Client) ListBackups(ctx context.Context, projectID, environmentID, databaseID string) iter.Seq2[*databasev1.Backup, error]
```

ListBackups lazily iterates the Database's base backups, scheduled and
manual.

### `Client.ListDatabases`

```go
func (c *Client) ListDatabases(ctx context.Context, projectID, environmentID string) iter.Seq2[*databasev1.Database, error]
```

ListDatabases lazily iterates every Database in the Environment.

### `Client.ListRestorePoints`

```go
func (c *Client) ListRestorePoints(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.RestorePoints, error)
```

ListRestorePoints says how far back the Database can be restored to.

### `Client.ReadDatabaseCredentials`

```go
func (c *Client) ReadDatabaseCredentials(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.DatabaseCredentials, error)
```

ReadDatabaseCredentials returns the owner's password in plaintext. Every
call is audited server-side.

### `Client.RotateDatabaseCredentials`

```go
func (c *Client) RotateDatabaseCredentials(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.RotateDatabaseCredentialsResponse, error)
```

RotateDatabaseCredentials replaces the owner's password. The response names
the ConfigRevisions that expose the credentials; Pods holding the old value
keep it until they restart.

### `Client.StartDatabase`

```go
func (c *Client) StartDatabase(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.Database, error)
```

StartDatabase resumes a stopped Database.

### `Client.StopDatabase`

```go
func (c *Client) StopDatabase(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.Database, error)
```

StopDatabase hibernates the Database: Pods are removed, volumes stay.

### `Client.TriggerBackup`

```go
func (c *Client) TriggerBackup(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.Backup, error)
```

TriggerBackup starts a base backup now and returns it; follow it with
ListBackups.

### `Client.UpdateDatabase`

```go
func (c *Client) UpdateDatabase(ctx context.Context, req *databasev1.UpdateDatabaseRequest) (*databasev1.Database, error)
```

UpdateDatabase changes only the fields named in req.UpdateMask, taken from
req.Resource.

### `Client.WaitBackup`

```go
func (c *Client) WaitBackup(ctx context.Context, projectID, environmentID, databaseID, backupID string, interval time.Duration) (*databasev1.Backup, error)
```

WaitBackup polls ListBackups until the Backup is settled. There is no
GetBackup, so a Backup missing from the list is a NotFound error.

### `Client.WaitDatabase`

```go
func (c *Client) WaitDatabase(ctx context.Context, projectID, environmentID, databaseID string, interval time.Duration) (*databasev1.Database, error)
```

WaitDatabase polls the Database every interval (a default when not positive)
until it is settled (AVAILABLE, FAILED, STOPPED or DELETED) and returns it.
A FAILED Database is returned without an error; the caller decides what that
means. It stops with ctx's error if ctx ends first.

### `Client.WaitDatabaseDeleted`

```go
func (c *Client) WaitDatabaseDeleted(ctx context.Context, projectID, environmentID, databaseID string, interval time.Duration) error
```

WaitDatabaseDeleted waits until the Database is gone, and fails when its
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

WithCreateRetry sets how many times CreateDatabase is attempted in total
(attempts >= 1) and the fixed delay between attempts when the server answers
UNAVAILABLE.

