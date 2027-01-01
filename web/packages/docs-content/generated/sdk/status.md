# Package status

```go
import "github.com/lon9/minerva/sdk/go/status"
```

Package status holds the one terminal-state rule for every resource (ADR-0136):
clients decide "done, failed, or still moving" from the common ResourceStatus
and never from a per-resource enum.

## Functions

### `Available`

```go
func Available(s *commonv1.ResourceStatus) bool
```

Available reports whether the resource is usable or finished successfully.

### `Blocked`

```go
func Blocked(s *commonv1.ResourceStatus) bool
```

Blocked reports whether the resource is still moving (IN_PROGRESS or
DELETING) but only a person's action finishes it. Waiters treat it as a
failure and show the reason.

### `Failed`

```go
func Failed(s *commonv1.ResourceStatus) bool
```

Failed reports whether the resource needs the user's attention.

### `Label`

```go
func Label(p commonv1.ResourcePhase) string
```

Label is the short human-readable name of a phase (Console and CLI tables).

### `Settled`

```go
func Settled(s *commonv1.ResourceStatus) bool
```

Settled reports whether the resource has stopped moving on its own:
AVAILABLE, FAILED, STOPPED or DELETED. A nil or unspecified status is not
settled, so a server that forgot to set it makes a waiter time out rather
than succeed.

### `Summary`

```go
func Summary(s *commonv1.ResourceStatus) string
```

Summary renders "Failed: ProgressDeadlineExceeded - message" for a log line
or an error; the reason and message are omitted when empty.

