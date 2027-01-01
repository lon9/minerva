# Package projectplatform

```go
import "github.com/lon9/minerva/sdk/go/projectplatform"
```

Package projectplatform wraps the generated ProjectPlatformAdminService gRPC
stub (ADR-0057) with a 1:1, UX-free client: no confirmation prompts, no output
formatting, just proto-faithful methods - mirrors sdk/go/platformadmin's shape
exactly, just for Project Service's Operator-facing RPC surface instead of
IAM's. cli-operator is the only place that layer of judgment belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the docs/design/operator-cli-sdk-design.md 8 章 operator.Client's
ProjectPlatform field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a projectplatform.Client on top of an already-dialed
connection (operator.Client.Conn(), which has auth/interceptor plumbing
already wired). Callers never construct the generated stub client
themselves.

The connection must reach ProjectPlatformAdminService through
Traefik's internal entryPoint (ForwardAuth-guarded, ADR-0057) - dialing
project-admin's internal listener directly bypasses the ForwardAuth
middleware that sets the X-Minerva-Principal-* headers RequireOperator
depends on, and the RPC below will be rejected as unable to identify its
caller.

### `Client.EnableCoreServicesForInternalProject`

```go
func (c *Client) EnableCoreServicesForInternalProject(ctx context.Context) (*projectv1.EnableCoreServicesForInternalProjectResponse, error)
```

EnableCoreServicesForInternalProject re-runs CreateProject's
CoreServiceEnabler grants (e.g. notification-worker's
"iam.security.reviewer" self-grant) against the fixed-ID internal Project
(ADR-0025 Decision 1, ADR-0057), which never goes through CreateProject
itself. Takes no parameters by design (ADR-0022 Decision 4's shape):
the target Project is fixed server-side, never caller-supplied. Idempotent
- safe to call more than once, e.g. after a new CoreServiceEnabler is wired
up.

### `Client.FindMissingResources`

```go
func (c *Client) FindMissingResources(ctx context.Context, projectIDs, environmentIDs []string) (*projectv1.FindMissingResourcesResponse, error)
```

FindMissingResources returns the given Project and Environment IDs that do
not exist (or, for Projects, are deleted). At most 500 IDs per list.

### `Client.GetProjectDeletion`

```go
func (c *Client) GetProjectDeletion(ctx context.Context, projectID string) (*projectv1.GetProjectDeletionResponse, error)
```

GetProjectDeletion returns one Project's deletion state, timestamps,
tasks and dependency edges.

### `Client.GetProjectOrganizations`

```go
func (c *Client) GetProjectOrganizations(ctx context.Context, projectIDs []string) (*projectv1.GetProjectOrganizationsResponse, error)
```

GetProjectOrganizations resolves each Project's owning Organization in one
batch (project_id -> organization_id). Unknown owners are omitted.

### `Client.GetProjectState`

```go
func (c *Client) GetProjectState(ctx context.Context, projectID string) (*projectv1.GetProjectStateResponse, error)
```

GetProjectState reports whether a Project is fully deleted (the DELETED
tombstone) and which workload cluster it runs on. An unknown project_id
returns deleted=false rather than an error.

### `Client.ListClusters`

```go
func (c *Client) ListClusters(ctx context.Context) ([]*projectv1.ClusterInfo, error)
```

ListClusters returns every registered workload cluster in registration
order. The server does not page this list.

### `Client.ListFiringAlerts`

```go
func (c *Client) ListFiringAlerts(ctx context.Context) ([]*projectv1.FiringAlert, error)
```

ListFiringAlerts returns the alerts Alertmanager reports as firing now,
without the Watchdog heartbeat. Operators only.

### `Client.ListProjectDeletions`

```go
func (c *Client) ListProjectDeletions(ctx context.Context, stateFilter ...projectv1.ProjectState) iter.Seq2[*projectv1.ProjectDeletionSummary, error]
```

ListProjectDeletions lazily iterates Projects being deleted, filtered by
stateFilter (empty means every deletion state).

### `Client.ListProjectIdsByOrganization`

```go
func (c *Client) ListProjectIdsByOrganization(ctx context.Context, organizationID string, pageSize int32, pageToken string) (*projectv1.ListProjectIdsByOrganizationResponse, error)
```

ListProjectIdsByOrganization returns one page of the ids of the Projects an
Organization owns, deleted ones included (page_size at most 500; pass the
returned next_page_token to continue). Trusted system services only.

### `Client.RecordClusterVerification`

```go
func (c *Client) RecordClusterVerification(ctx context.Context, clusterID, fingerprint string) (*projectv1.ClusterInfo, error)
```

RecordClusterVerification records that the cluster passed the acceptance
check run while its connection_fingerprint was fingerprint. Call it only
after the checks really passed: the Platform does not repeat them. Operators
only.

### `Client.RemoveCluster`

```go
func (c *Client) RemoveCluster(ctx context.Context, clusterID string) error
```

RemoveCluster takes a STANDBY cluster that never had a Project out of the
registry. It deletes the registration only: while project-admin's cluster
list has the cluster it is refused. Operators only.

### `Client.ReserveQuota`

```go
func (c *Client) ReserveQuota(ctx context.Context, projectID, kind string, delta int32) (*projectv1.ReserveQuotaResponse, error)
```

ReserveQuota reserves (delta > 0) or returns (delta < 0) quota of kind for a
Project. Trusted system services only.

### `Client.RetryProjectDeletionTask`

```go
func (c *Client) RetryProjectDeletionTask(ctx context.Context, projectID, serviceName string) error
```

RetryProjectDeletionTask puts one FAILED deletion task back to PENDING with
its attempts reset.

### `Client.SetClusterState`

```go
func (c *Client) SetClusterState(ctx context.Context, clusterID, state string) (*projectv1.ClusterInfo, error)
```

SetClusterState moves a workload cluster to STANDBY, ACTIVE or DRAINING
and returns it. Becoming ACTIVE needs a current acceptance check. Operators
only.

### `Client.SkipProjectDeletionTask`

```go
func (c *Client) SkipProjectDeletionTask(ctx context.Context, projectID, serviceName, reason string) error
```

SkipProjectDeletionTask marks one FAILED deletion task SKIPPED. reason is
required and recorded in the audit log.

### `Client.UpdateClusterLimits`

```go
func (c *Client) UpdateClusterLimits(ctx context.Context, req *projectv1.UpdateClusterLimitsRequest) (*projectv1.ClusterInfo, error)
```

UpdateClusterLimits changes the lines req.UpdateMask names (placement_units,
capacity_units, function_placement, function_capacity), taking their
new values from req.Resource; the lines it leaves out stay as they are.
It returns the cluster. Operators only.

