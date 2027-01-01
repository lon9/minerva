# Package ai

```go
import "github.com/lon9/minerva/sdk/go/ai"
```

Package ai wraps the generated AiService gRPC stub (ai-service-design.md 5.1)
with a UX-free client: no output formatting and no defaults beyond what the
server applies. Responses never carry an API key; the key only travels in
CreateCredentialInput / UpdateCredentialInput.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.AI field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds an ai.Client on top of an already-dialed connection
(paas.Client.Conn(), which has auth/interceptor plumbing already wired).

### `Client.AnalyzeFailure`

```go
func (c *Client) AnalyzeFailure(ctx context.Context, projectID, environmentID string, target FailureTarget) (*aiv1.AnalyzeFailureResult, error)
```

AnalyzeFailure asks the AI service to investigate a failed deployment with
read-only tools and waits for its structured diagnosis, which can take
minutes. It runs with the caller's own permissions.

### `Client.Chat`

```go
func (c *Client) Chat(ctx context.Context, projectID string, messages []*aiv1.ChatMessage) iter.Seq2[*aiv1.ChatEvent, error]
```

Chat opens a Chat server-stream and lazily yields each ChatEvent: tool calls
and results (names and success only), then one final Done. The server keeps
no history, so messages is the whole conversation, oldest first, and must
end with a USER message. Like AnalyzeFailure it runs with the caller's own
permissions. Breaking out of the loop or cancelling ctx stops the run.

### `Client.CreateCredential`

```go
func (c *Client) CreateCredential(ctx context.Context, in CreateCredentialInput) (*aiv1.AiCredential, error)
```

CreateCredential stores a credential after the server verifies it against
the provider; a failed verification stores nothing.

### `Client.DeleteCredential`

```go
func (c *Client) DeleteCredential(ctx context.Context, id string) error
```

DeleteCredential removes a credential and its encrypted key.

### `Client.DesignArchitecture`

```go
func (c *Client) DesignArchitecture(ctx context.Context, projectID, environmentID, requirements string) (*aiv1.DesignArchitectureResult, error)
```

DesignArchitecture asks the AI service to turn natural-language requirements
into a manifest for `minerva apply`. It runs with the caller's own
permissions and never applies anything: the response's ManifestYaml is
re-validated by the server, and Valid reports whether it passed. An empty
environmentID lets the design pick one.

### `Client.GetCredential`

```go
func (c *Client) GetCredential(ctx context.Context, id string) (*aiv1.AiCredential, error)
```

GetCredential returns one credential (never its key).

### `Client.GetEffectiveCredential`

```go
func (c *Client) GetEffectiveCredential(ctx context.Context, projectID string) (*aiv1.GetEffectiveAiCredentialResponse, error)
```

GetEffectiveCredential reports which credential a Project resolves to
(PROJECT, else ORGANIZATION); Available=false means AI features are off.

### `Client.GetUsage`

```go
func (c *Client) GetUsage(ctx context.Context, projectID string, days int32) (*aiv1.GetAiUsageResponse, error)
```

GetUsage returns the Project's token usage per UTC day and feature over the
last days days (0 means the server default of 30; the maximum is 90).

### `Client.ListCredentials`

```go
func (c *Client) ListCredentials(ctx context.Context, scope aiv1.AiCredentialScope, scopeID string) ([]*aiv1.AiCredential, error)
```

ListCredentials returns the credential of an ORGANIZATION or PROJECT scope
(zero or one entry, as a scope holds at most one).

### `Client.SetCredentialEnabled`

```go
func (c *Client) SetCredentialEnabled(ctx context.Context, id string, enabled bool) (*aiv1.AiCredential, error)
```

SetCredentialEnabled stops or resumes a credential without deleting it.

### `Client.UpdateCredential`

```go
func (c *Client) UpdateCredential(ctx context.Context, in UpdateCredentialInput) (*aiv1.AiCredential, error)
```

UpdateCredential changes a credential; the server re-verifies when the key,
base URL or models change.

### `Client.VerifyCredential`

```go
func (c *Client) VerifyCredential(ctx context.Context, id string) (*aiv1.AiCredential, error)
```

VerifyCredential re-runs the provider check on a stored credential.
A provider-side failure is reported in the returned credential's LastError,
not as an error.

### `CreateCredentialInput`

```go
type CreateCredentialInput struct {
	Scope      aiv1.AiCredentialScope
	ScopeID    string
	Provider   aiv1.AiProvider
	BaseURL    string
	APIKey     string
	FastModel  string
	SmartModel string
}
```

CreateCredentialInput holds CreateAiCredential's inputs. Scope is
ORGANIZATION or PROJECT; the OPERATOR scope has its own service.

### `FailureTarget`

```go
type FailureTarget struct {
	// Has unexported fields.
}
```

FailureTarget is what AnalyzeFailure investigates: exactly one of a Build,
a Release or an Application. Build it with BuildTarget, ReleaseTarget or
ApplicationTarget; the zero value is rejected.

### `ApplicationTarget`

```go
func ApplicationTarget(id string) FailureTarget
```

ApplicationTarget targets an Application.

### `BuildTarget`

```go
func BuildTarget(id string) FailureTarget
```

BuildTarget targets a Build.

### `ReleaseTarget`

```go
func ReleaseTarget(id string) FailureTarget
```

ReleaseTarget targets a Release.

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

UpdateCredentialInput holds UpdateAiCredential's inputs. An empty APIKey
keeps the stored key.

