# Package aiplatform

```go
import "github.com/lon9/minerva/sdk/go/aiplatform"
```

Package aiplatform wraps the generated AiOperatorService gRPC stub
(ai-service-design.md 5.2) with a 1:1, UX-free client: the Operator's
own LLM credential (a single row, never used to resolve tenant requests).
Responses never carry an API key; the key only travels in CreateCredentialInput
/ UpdateCredentialInput.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is operator.Client's AIPlatform field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds an aiplatform.Client on top of an already-dialed connection
(operator.Client.Conn(), which has auth/interceptor plumbing already wired).

The connection must reach AiOperatorService through Traefik's internal
entryPoint (ForwardAuth-guarded); the is_operator guard depends on the
trusted-caller headers ForwardAuth sets.

### `Client.CreateCredential`

```go
func (c *Client) CreateCredential(ctx context.Context, in CreateCredentialInput) (*aiv1.AiCredential, error)
```

CreateCredential stores the Operator credential after the server verifies it
against the provider; a failed verification stores nothing.

### `Client.DeleteCredential`

```go
func (c *Client) DeleteCredential(ctx context.Context, id string) error
```

DeleteCredential removes the credential and its encrypted key.

### `Client.GetCredential`

```go
func (c *Client) GetCredential(ctx context.Context) (*aiv1.AiCredential, error)
```

GetCredential returns the Operator credential (never its key); NotFound if
none is registered.

### `Client.SetCredentialEnabled`

```go
func (c *Client) SetCredentialEnabled(ctx context.Context, id string, enabled bool) (*aiv1.AiCredential, error)
```

SetCredentialEnabled stops or resumes the credential without deleting it.

### `Client.UpdateCredential`

```go
func (c *Client) UpdateCredential(ctx context.Context, in UpdateCredentialInput) (*aiv1.AiCredential, error)
```

UpdateCredential changes the credential; the server re-verifies when the
key, base URL or models change.

### `Client.VerifyCredential`

```go
func (c *Client) VerifyCredential(ctx context.Context, id string) (*aiv1.AiCredential, error)
```

VerifyCredential re-runs the provider check. A provider-side failure is
reported in the returned credential's LastError, not as an error.

### `CreateCredentialInput`

```go
type CreateCredentialInput struct {
	Provider   aiv1.AiProvider
	BaseURL    string
	APIKey     string
	FastModel  string
	SmartModel string
}
```

CreateCredentialInput holds CreateOperatorAiCredential's inputs.

### `UpdateCredentialInput`

```go
type UpdateCredentialInput struct {
	ID         string
	BaseURL    string
	APIKey     string
	FastModel  string
	SmartModel string
	// ETag is the one read from the credential; a stale one fails with Aborted.
	ETag string
}
```

UpdateCredentialInput holds UpdateOperatorAiCredential's inputs. An empty
APIKey keeps the stored key.

