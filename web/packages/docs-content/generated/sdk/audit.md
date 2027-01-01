# Package audit

```go
import "github.com/lon9/minerva/sdk/go/audit"
```

Package audit wraps the generated AuditService gRPC stub
(docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client: no
confirmation prompts, no output formatting, just proto-faithful methods plus
List* pagination hidden behind sdk/go/internal/paging iterators. The minerva CLI
(cli/pkg/audit) is the only place that layer of judgment belongs. It never talks
to AuditIngestService (internal-only, no CLI/SDK surface, audit-log-design.md 5
章) or AuditPlatformAdminService (Operator or trusted system service, exposed via
cli-operator instead).

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.Audit field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds an audit.Client on top of an already-dialed connection
(paas.Client.Conn(), which has auth/interceptor plumbing already wired
- design doc 3-4 章). Callers never construct the generated stub client
themselves.

### `Client.GetArchiveSigningKeys`

```go
func (c *Client) GetArchiveSigningKeys(ctx context.Context, projectID string) ([]*auditv1.ArchiveSigningKey, error)
```

GetArchiveSigningKeys returns the public keys that verify projectID's
archive manifests, oldest first, so retired keys still verify old batches
(audit-log-design.md 4.5 節). A tenant verifies the manifest chain with these
rather than with the copy in the bucket the platform writes to.

### `Client.GetAuditEvent`

```go
func (c *Client) GetAuditEvent(ctx context.Context, projectID, eventID string) (*auditv1.AuditEvent, error)
```

GetAuditEvent returns the AuditEvent identified by eventID within
projectID's scope.

### `Client.GetRetentionPolicy`

```go
func (c *Client) GetRetentionPolicy(ctx context.Context, projectID string) (*auditv1.RetentionPolicy, error)
```

GetRetentionPolicy returns projectID's retention/archive policy
(audit-log-design.md 4.2 節).

### `Client.ListAuditEvents`

```go
func (c *Client) ListAuditEvents(ctx context.Context, filter ListAuditEventsFilter) iter.Seq2[*auditv1.AuditEvent, error]
```

ListAuditEvents lazily iterates every AuditEvent matching filter.

### `Client.UpdateRetentionPolicy`

```go
func (c *Client) UpdateRetentionPolicy(ctx context.Context, params UpdateRetentionPolicyParams) (*auditv1.RetentionPolicy, error)
```

UpdateRetentionPolicy updates projectID's retention/archive policy.

### `ListAuditEventsFilter`

```go
type ListAuditEventsFilter struct {
	ProjectID    string
	Start        time.Time
	End          time.Time
	ActorID      string
	ActorType    auditv1.ActorType
	Action       string
	ResourceType string
	ResourceID   string
	Outcome      auditv1.Outcome
}
```

ListAuditEventsFilter holds ListAuditEvents' optional filters
(audit-log-design.md 3.2 節). Zero-value fields mean "unfiltered", matching
ListAuditEventsRequest's own semantics; ProjectID is the only required
field.

### `UpdateRetentionPolicyParams`

```go
type UpdateRetentionPolicyParams struct {
	ProjectID             string
	RetentionClass        auditv1.RetentionClass
	ArchiveEnabled        bool
	ArchiveBucket         string
	ConfirmArchiveDisable string
	// ETag is the one read from the policy; a stale one fails with Aborted.
	ETag string
}
```

UpdateRetentionPolicyParams holds UpdateRetentionPolicy's request fields.
ConfirmArchiveDisable is only required by the server when flipping
ArchiveEnabled from true to false (audit-log-design.md 4.3 節); it must equal
ProjectID. ArchiveBucket names the same-Project Storage Bucket that receives
the archive: required when enabling, locked while enabled, and left empty to
keep the stored one (audit-log-design.md 4.5 節).

