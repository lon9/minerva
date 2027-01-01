# Package auth

```go
import "github.com/lon9/minerva/sdk/go/auth"
```

Package auth resolves and persists CLI/SDK credentials for the minerva Go SDK
(docs/design/cli-sdk-design.md 4 章): Device Authorization Grant for interactive
User login (ADR-0018), Client Credentials for ServiceAccounts, and the on-disk
cache that lets a `minerva auth login`-ed developer's SDK-based scripts reuse
the same credentials.

## Constants

```go
const (
	EnvServiceAccountClientID     = "MINERVA_SERVICE_ACCOUNT_CLIENT_ID"
	EnvServiceAccountClientSecret = "MINERVA_SERVICE_ACCOUNT_CLIENT_SECRET"
)
```

Environment variables consulted by Resolver at priority #2 (design doc 4.1
章): ServiceAccount credentials for non-interactive (CI/CD) use.

```go
const (
	// DefaultWorkloadIdentityTokenPath is where the platform mounts the
	// projected ServiceAccount token into a Function or Application Pod.
	DefaultWorkloadIdentityTokenPath = "/var/run/secrets/minerva/workload-identity/token"
)
const GatewayAudience = "minerva-gateway"
```

GatewayAudience is the audience the minerva gateway requires of every access
token. Hydra only puts it in aud when the token request asks for it, so a
Client Credentials request without it yields a token the gateway answers 401
to on every API.

## Variables

```go
var ErrProjectedTokenNotRotated = errors.New("projected token has not been rotated since its last exchange")
```

ErrProjectedTokenNotRotated is returned by Token when the cached access
token has expired and the projected token on disk is still the one already
exchanged, so another exchange would be refused. The kubelet rotates the
projected token at 80% of its lifetime; retry after a short wait.

## Functions

### `DefaultCredentialsPath`

```go
func DefaultCredentialsPath() (string, error)
```

DefaultCredentialsPath returns "$XDG_CONFIG_HOME/minerva/credentials.json"
(os.UserConfigDir()-based, design doc 4.2 章):
"~/.config/minerva/credentials.json" on Linux.

### `GetServiceAccountToken`

```go
func GetServiceAccountToken(ctx context.Context, cfg ServiceAccountConfig) (*oauth2.Token, error)
```

GetServiceAccountToken exchanges a ServiceAccount's client_id/ client_secret
for an access token via the Client Credentials grant (design doc 4.1 章
resolution priority #1/#2's ServiceAccount path).

### `RevokeToken`

```go
func RevokeToken(ctx context.Context, revocationURL, clientID, token string) error
```

RevokeToken calls revocationURL (Hydra's public "/oauth2/revoke", RFC 7009)
to invalidate token, identifying the CLI's public OAuth2 client via clientID
(no client_secret - it's a public client, ADR-0018). Used by `minerva auth
revoke` (design doc 4.2 章) before deleting the local credentials.json entry,
so a revoked refresh_token can't keep minting access tokens even if the
local file were somehow reused.

### `StartDeviceLogin`

```go
func StartDeviceLogin(ctx context.Context, cfg DeviceFlowConfig) (*oauth2.DeviceAuthResponse, error)
```

StartDeviceLogin requests a device code from Hydra (RFC 8628 step 1,
ADR-0018 step 1). Callers show the returned UserCode/VerificationURI to the
user, then pass the response to WaitForDeviceLogin.

### `WaitForDeviceLogin`

```go
func WaitForDeviceLogin(ctx context.Context, cfg DeviceFlowConfig, da *oauth2.DeviceAuthResponse) (*oauth2.Token, error)
```

WaitForDeviceLogin polls Hydra's token endpoint until the user completes
authorization in their browser, or the device code expires (RFC 8628
step 3, ADR-0018 step 3). It blocks for the duration of that polling;
ctx cancellation is the caller's way to abandon it early (e.g. on SIGINT).

## Types

### `Credentials`

```go
type Credentials struct {
	RefreshToken string    `json:"refresh_token,omitempty"`
	AccessToken  string    `json:"access_token,omitempty"`
	Expiry       time.Time `json:"expiry"`

	ServiceAccountClientID     string `json:"service_account_client_id,omitempty"`
	ServiceAccountClientSecret string `json:"service_account_client_secret,omitempty"`
}
```

Credentials holds one profile's persisted OAuth2 tokens (design doc 4.2 章).
AccessToken/Expiry are cached only to avoid a redundant refresh on every CLI
invocation; RefreshToken is the actual long-lived secret for a User login.
ServiceAccountClientID/ServiceAccountClientSecret are set instead,
by `minerva auth login --service-account-key=<file>`, for a ServiceAccount
login - the two shapes are mutually exclusive within one profile.

### `DeviceFlowConfig`

```go
type DeviceFlowConfig struct {
	// ClientID is the public OAuth2 client ADR-0018/RegisterDeviceFlowClient
	// registers for the CLI (no client_secret - device flow proves
	// possession via the user_code entered in a browser instead).
	ClientID string
	// DeviceAuthURL/TokenURL are Hydra's public endpoints
	// ("/oauth2/device/auth", "/oauth2/token"), resolved from the active
	// profile (design doc 5 章).
	DeviceAuthURL string
	TokenURL      string
	// Scopes requests "openid offline_access" in production, matching what
	// RegisterDeviceFlowClient grants server-side.
	Scopes []string
}
```

DeviceFlowConfig identifies the Hydra OAuth2 client and endpoints used for
the CLI's Device Authorization Grant login (ADR-0018).

### `Resolver`

```go
type Resolver struct {
	// Profile selects which Store entry backs priority #3. Required only
	// for the User fallback.
	Profile string
	// Store persists/looks up the User's refresh token. Required only for
	// the User fallback.
	Store *Store
	// ServiceAccount, if non-nil, is used directly (priority #1) without
	// consulting env vars or Store.
	ServiceAccount *ServiceAccountConfig
	// DeviceFlowClientID/DeviceFlowTokenURL identify the CLI's public OAuth2
	// client (ADR-0018) used to refresh a User's access token from its
	// stored refresh_token (priority #3), and back priority #2's
	// ServiceAccount token URL when TokenURL isn't otherwise specified.
	DeviceFlowClientID string
	DeviceFlowTokenURL string
	// GatewayURL is the gateway origin for the Workload Identity exchange
	// (priority #3). Workload Identity is only considered when it is set.
	GatewayURL string
	// WorkloadIdentityTokenPath is the projected token file; empty uses
	// DefaultWorkloadIdentityTokenPath.
	WorkloadIdentityTokenPath string

	// Has unexported fields.
}
```

Resolver produces a valid bearer access token for gRPC calls, resolving
credentials in the priority order design doc 4.1 章 specifies:

 1. ServiceAccount, if set explicitly (e.g. the SDK's WithServiceAccountKey)
 2. MINERVA_SERVICE_ACCOUNT_CLIENT_ID / _CLIENT_SECRET env vars
 3. Workload Identity, when GatewayURL is set and a projected token exists
 4. a ServiceAccount saved in Store for Profile
 5. a User's saved refresh_token for Profile, loaded from Store

Refreshing a User's access token is single-flighted per profile (design doc
4.3 章): concurrent gRPC calls sharing an expired token trigger at most one
refresh request, and every caller waiting on it observes the same refreshed
token. Other processes are kept out by the Store's lock: Hydra revokes the
whole login when a refresh token is presented twice.

### `Resolver.Token`

```go
func (r *Resolver) Token(ctx context.Context) (string, error)
```

Token returns a valid bearer access token, resolving credentials per the
priority order documented on Resolver.

### `ServiceAccountConfig`

```go
type ServiceAccountConfig struct {
	ClientID     string
	ClientSecret string
	TokenURL     string
	Scopes       []string
	// Audience is the token's aud; empty means GatewayAudience.
	Audience string
}
```

ServiceAccountConfig identifies a ServiceAccount's Hydra OAuth2 client
credentials (design doc 4 章; iam-service-design.md 3 章's existing Client
Credentials policy for ServiceAccounts - CreateServiceAccount returns
exactly these two values).

### `Store`

```go
type Store struct {
	Path string
}
```

Store persists Credentials keyed by profile name in a single JSON file
(design doc 4.2 章). The zero value is not usable; Path must be set
(DefaultCredentialsPath for production use, or a temp file in tests).

### `Store.Delete`

```go
func (s *Store) Delete(profile string) error
```

Delete removes profile's entry, leaving every other profile untouched.

### `Store.Load`

```go
func (s *Store) Load(profile string) (Credentials, error)
```

Load reads profile's Credentials, returning an error if the file or the
profile entry within it does not exist.

### `Store.Save`

```go
func (s *Store) Save(profile string, creds Credentials) error
```

Save writes creds under profile, creating the file (mode 0600, design doc
4.2 章) if it does not exist yet and preserving every other profile already
stored in it.

### `WorkloadIdentity`

```go
type WorkloadIdentity struct {
	// Has unexported fields.
}
```

WorkloadIdentity authenticates a Function or Application to Minerva as
its own ServiceAccount: it exchanges the projected Kubernetes token for a
short-lived access token and caches it until shortly before expiry.

The cache is required, not an optimisation: Hydra accepts a projected
token's jti only once, so a second exchange of the same token fails (503)
until the kubelet rotates it. Token therefore never sends a projected token
twice, and while a refresh cannot succeed it keeps serving the cached access
token until that expires. Callers must reuse Token's result rather than
retry the exchange.

It speaks the Connect JSON encoding over plain HTTP so the SDK needs no
extra dependency; send the returned token as "Authorization: Bearer ...".

### `NewWorkloadIdentity`

```go
func NewWorkloadIdentity(baseURL, tokenPath string) *WorkloadIdentity
```

NewWorkloadIdentity returns a client that exchanges tokens at baseURL (the
Minerva gateway origin) using the projected token read from tokenPath.
An empty tokenPath uses DefaultWorkloadIdentityTokenPath.

### `WorkloadIdentity.Token`

```go
func (w *WorkloadIdentity) Token(ctx context.Context) (string, error)
```

Token returns a valid access token, exchanging the projected token when
none is cached or the cached one is about to expire. The projected token is
re-read from disk on every exchange because the kubelet rotates it.

