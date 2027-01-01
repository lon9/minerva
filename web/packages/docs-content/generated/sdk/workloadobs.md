# Package workloadobs

```go
import "github.com/lon9/minerva/sdk/go/workloadobs"
```

Package workloadobs wraps the generated WorkloadObservabilityService gRPC stub
(docs/design/cli-sdk-design.md 8.2 章, workload-observability-design.md) with
a UX-free client: no output formatting and no defaults beyond what the server
applies. Logs are exposed as a lazy iterator over the server stream; metrics
return the fixed series' points. The minerva CLI (cli/pkg/workloadobs) is the
only place that layer of judgment belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.WorkloadObs field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a workloadobs.Client on top of an already-dialed connection
(paas.Client.Conn(), which has auth/interceptor plumbing already wired
- design doc 3-4 章). Callers never construct the generated stub client
themselves.

### `Client.GetWorkloadLogs`

```go
func (c *Client) GetWorkloadLogs(ctx context.Context, w Workload, opts LogsOptions) iter.Seq2[*workloadobsv1.LogEntry, error]
```

GetWorkloadLogs lazily yields the workload's log entries in ascending time
order. Ranging stops the stream by breaking out of the loop or cancelling
ctx. With opts.Follow, a stream the server ends (the access token expired)
is followed again from 30s before the newest entry, without yielding an
entry twice.

### `Client.GetWorkloadMetrics`

```go
func (c *Client) GetWorkloadMetrics(ctx context.Context, w Workload, metric workloadobsv1.WorkloadMetric, start, end time.Time, step time.Duration) ([]*workloadobsv1.MetricPoint, error)
```

GetWorkloadMetrics returns one fixed metric series over [start, end].
A zero step lets the server choose one from the range; the server enforces
its own range and step bounds.

### `Client.QueryWorkloadLogs`

```go
func (c *Client) QueryWorkloadLogs(ctx context.Context, w Workload, opts LogsOptions) ([]*workloadobsv1.LogEntry, error)
```

QueryWorkloadLogs returns the workload's most recent log entries (at most
opts.Limit, newest kept) in ascending time order as one response. Unlike
GetWorkloadLogs it cannot follow: opts.Follow is rejected before any RPC.

### `LogsOptions`

```go
type LogsOptions struct {
	// Start and End bound the time range; a zero time is omitted. End is
	// ignored by the server when Follow is set.
	Start, End time.Time
	// Limit is the maximum number of lines; 0 uses the server default.
	Limit int32
	// Pod and Container are exact matches; empty matches all.
	Pod, Container string
	// Contains is a case-sensitive substring of the log line.
	Contains string
	// MinLevel keeps only lines at this level or above, as read from the text of
	// each line; unspecified keeps every line.
	MinLevel workloadobsv1.LogLevel
	// Follow keeps the stream open for new lines up to the server's limit.
	Follow bool
}
```

LogsOptions holds GetWorkloadLogs' optional filters. Zero values mean "let
the server choose", matching GetWorkloadLogsRequest's own semantics.

### `Workload`

```go
type Workload struct {
	ProjectID     string
	EnvironmentID string
	Kind          workloadobsv1.WorkloadKind
	ID            string
}
```

Workload identifies the workload whose logs or metrics are read. The server
verifies EnvironmentID belongs to ProjectID and authorizes on ProjectID.

