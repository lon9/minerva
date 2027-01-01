# Package platformadmin

```go
import "github.com/lon9/minerva/sdk/go/platformadmin"
```

Package platformadmin wraps the generated IamPlatformAdminService gRPC stub
(docs/design/operator-cli-sdk-design.md 8 章) with a 1:1, UX-free client:
no confirmation prompts, no output formatting, just proto-faithful methods
plus List* pagination hidden behind sdk/go/internal/paging iterators - mirrors
sdk/go/iam's shape exactly, just for the Operator-facing RPC surface (ADR-0022)
instead of the tenant-facing one. cli-operator is the only place that layer of
judgment belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the docs/design/operator-cli-sdk-design.md 8 章
operator.Client.PlatformAdmin field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a platformadmin.Client on top of an already-dialed
connection (operator.Client.Conn(), which has auth/interceptor plumbing
already wired). Callers never construct the generated stub client
themselves.

The connection must reach IamPlatformAdminService through Traefik's
internal entryPoint (ForwardAuth-guarded, ADR-0022) - dialing IAM Admin's
platform-admin port directly bypasses the ForwardAuth middleware that sets
the X-Minerva-Principal-* headers requireOperator depends on, and every RPC
below will be rejected as unable to identify its caller.

### `Client.CheckClusterTokenTrust`

```go
func (c *Client) CheckClusterTokenTrust(ctx context.Context, token string) (*iamv1.CheckClusterTokenTrustResponse, error)
```

CheckClusterTokenTrust asks whether IAM accepts the signature and issuer
of a workload cluster's token issued for pkg/clustertrust.Audience,
and returns that cluster and the token's subject (ADR-0147). A refusal is
FailedPrecondition with the reason.

### `Client.CheckUser`

```go
func (c *Client) CheckUser(ctx context.Context, principalID string) (bool, error)
```

CheckUser reports whether principalID belongs to a user. Organization
Service calls it before adding an owner; trusted system services only.

### `Client.CreateAccessRequest`

```go
func (c *Client) CreateAccessRequest(ctx context.Context, projectID, requestedRoleID, reason string) (*iamv1.AccessRequest, error)
```

CreateAccessRequest submits an access request for roleID on projectID.
The requester is always the caller themselves, resolved server-side from
ForwardAuth headers - never a request field.

### `Client.CreateIdentityProvider`

```go
func (c *Client) CreateIdentityProvider(ctx context.Context, req *iamv1.CreateIdentityProviderRequest) (*iamv1.IdentityProvider, error)
```

CreateIdentityProvider registers a source=api login IdP (ADR-0120).
The request's ClientSecret is write-only: the server encrypts it and never
returns it.

### `Client.CreateInternalServiceAccount`

```go
func (c *Client) CreateInternalServiceAccount(ctx context.Context, name string) (*iamv1.CreateInternalServiceAccountResponse, error)
```

CreateInternalServiceAccount idempotently creates (or finds, by name) a
ServiceAccount under the fixed internal Project (ADR-0025/0026). An empty
name is rejected server-side.

### `Client.DeactivateUser`

```go
func (c *Client) DeactivateUser(ctx context.Context, userID string) error
```

DeactivateUser deactivates userID (ADR-0139): the user cannot log in or
refresh, IAM Authz denies them, and their Hydra sessions are revoked.
An Operator cannot deactivate themselves. Idempotent.

### `Client.DeleteIdentityProvider`

```go
func (c *Client) DeleteIdentityProvider(ctx context.Context, id string) error
```

DeleteIdentityProvider deletes a source=api login IdP. source=config rows
and the last enabled IdP are FailedPrecondition.

### `Client.GetAppliedProjectServices`

```go
func (c *Client) GetAppliedProjectServices(ctx context.Context, projectID string) (version int64, found bool, err error)
```

GetAppliedProjectServices returns the version of the Project's enabled
services that authorization has applied; found is false when it has none.
Project Service reads it; trusted system services only.

### `Client.GetTrustedSystemServiceByName`

```go
func (c *Client) GetTrustedSystemServiceByName(ctx context.Context, serviceName string) (*iamv1.TrustedSystemService, error)
```

GetTrustedSystemServiceByName returns the trusted system service registered
under serviceName, including its operator_endpoint. NOT_FOUND when none is
registered. Callable by an Operator or by a trusted system service.

### `Client.GrantOperator`

```go
func (c *Client) GrantOperator(ctx context.Context, userID string) error
```

GrantOperator appoints userID as a Platform Operator. Only an existing
Operator may call this (requireOperator).

### `Client.GrantProjectAdminRole`

```go
func (c *Client) GrantProjectAdminRole(ctx context.Context, projectID string, principal *iamv1.Principal) (*iamv1.RoleBinding, error)
```

GrantProjectAdminRole binds the "admin" basic role on projectID to principal
(ADR-0031). Trusted system service only: the Project Service calls it with
its own ServiceAccount credentials, so an Operator credential is refused.
The admin role is resolved server-side, so no role id is passed.

### `Client.GrantRoleToProjectAgent`

```go
func (c *Client) GrantRoleToProjectAgent(ctx context.Context, projectID, roleName string) (*iamv1.RoleBinding, error)
```

GrantRoleToProjectAgent is called by a trusted system service itself,
not by a human Operator - exposed here for SDK completeness only
(ADR-0132). IAM binds roleName on projectID to that Project's own agent
(project-agent:<projectID>), derived from projectID; the role must be one
the caller declared in its DescribeCatalog grantable_roles.

### `Client.GrantRoleToServiceGroup`

```go
func (c *Client) GrantRoleToServiceGroup(ctx context.Context, projectID, roleName string) (*iamv1.RoleBinding, error)
```

GrantRoleToServiceGroup is called by a trusted system service itself
(with its own ServiceAccount credentials), not by a human Operator
(docs/design/operator-cli-sdk-design.md 6 章) - exposed here for SDK
completeness only. IAM binds roleName on projectID to the caller's
service group (ADR-0098); the role must be one the service declared in its
DescribeCatalog grantable_roles.

### `Client.InitializeServiceCatalog`

```go
func (c *Client) InitializeServiceCatalog(ctx context.Context, serviceName string) error
```

InitializeServiceCatalog pulls serviceName's own permission/predefined-role
catalog via its ServiceOperatorService.DescribeCatalog (reached at the
operator_endpoint it registered via RegisterTrustedSystemService, ADR-0029)
and registers it into IAM's permission catalog.

### `Client.JoinServiceGroup`

```go
func (c *Client) JoinServiceGroup(ctx context.Context, serviceAccountID, service string) error
```

JoinServiceGroup adds an ordinary ServiceAccount to service's group
(<service>-controllers in the internal Project, ADR-0151), creating the
group if absent. The account is not registered as a trusted system service;
it gains only the roles bound to the group. Idempotent. Operator only.

### `Client.LeaveServiceGroup`

```go
func (c *Client) LeaveServiceGroup(ctx context.Context, serviceAccountID, service string) error
```

LeaveServiceGroup removes the ServiceAccount from service's group.
Idempotent: a ServiceAccount that is not a member succeeds. Operator only.

### `Client.ListAccessRequests`

```go
func (c *Client) ListAccessRequests(ctx context.Context) iter.Seq2[*iamv1.AccessRequest, error]
```

ListAccessRequests lazily iterates every access request across every Project
- the Operator-wide queue (ADR-0023), not scoped to one Project.

### `Client.ListAllUsers`

```go
func (c *Client) ListAllUsers(ctx context.Context) iter.Seq2[*iamv1.User, error]
```

ListAllUsers lazily iterates every User on the platform regardless of
Organization. Operator Console only (ADR-0023 scope); the tenant ListUsers
returns only the caller's own Organization. Returns personal data (email).

### `Client.ListIdentityProviders`

```go
func (c *Client) ListIdentityProviders(ctx context.Context) ([]*iamv1.IdentityProvider, error)
```

ListIdentityProviders returns every login IdP. The RPC is not paginated.

### `Client.ListInternalServiceAccounts`

```go
func (c *Client) ListInternalServiceAccounts(ctx context.Context) iter.Seq2[*iamv1.ServiceAccount, error]
```

ListInternalServiceAccounts lazily iterates every ServiceAccount under the
fixed internal Project, trusted or not (ADR-0026).

### `Client.ListOperators`

```go
func (c *Client) ListOperators(ctx context.Context) iter.Seq2[string, error]
```

ListOperators lazily iterates every registered Platform Operator's User ID.

### `Client.ListProjectServiceAccounts`

```go
func (c *Client) ListProjectServiceAccounts(ctx context.Context, projectID string) iter.Seq2[*iamv1.ServiceAccount, error]
```

ListProjectServiceAccounts lazily iterates every ServiceAccount owned by
projectID, unlike ListInternalServiceAccounts which is fixed to the internal
Project. Returns no client credentials.

### `Client.ListRegisteredServices`

```go
func (c *Client) ListRegisteredServices(ctx context.Context) ([]*iamv1.RegisteredService, error)
```

ListRegisteredServices returns every registered service that has a
service_name, with its lifecycle declaration (ADR-0075). The registry is
small, so the result is not paginated. Callable by an Operator or by a
trusted system service.

### `Client.ListTrustedSystemServices`

```go
func (c *Client) ListTrustedSystemServices(ctx context.Context) iter.Seq2[*iamv1.TrustedSystemService, error]
```

ListTrustedSystemServices lazily iterates every registered trusted system
service.

### `Client.ReactivateUser`

```go
func (c *Client) ReactivateUser(ctx context.Context, userID string) error
```

ReactivateUser lets a deactivated user log in again (a fresh login is
needed; revoked sessions do not come back). Idempotent.

### `Client.RegisterPermission`

```go
func (c *Client) RegisterPermission(ctx context.Context, service, permissionKey string, tier iamv1.PermissionTier) error
```

RegisterPermission idempotently registers a permission_key under service
with the PermissionTier that decides which basic roles receive it
(ADR-0029). Meant to be called by a service's own startup/migration step,
not by a human Operator (docs/design/operator-cli-sdk-design.md 6 章) -
exposed here for SDK completeness only.

### `Client.RegisterPredefinedRole`

```go
func (c *Client) RegisterPredefinedRole(ctx context.Context, name string, permissionKeys []string) (*iamv1.Role, error)
```

RegisterPredefinedRole idempotently registers (or overwrites) a predefined
role's permission set.

### `Client.RegisterTrustedSystemService`

```go
func (c *Client) RegisterTrustedSystemService(ctx context.Context, serviceAccountID, serviceName, operatorEndpoint, serviceGroup string) error
```

RegisterTrustedSystemService registers the given ServiceAccount as a trusted
internal system service (ADR-0025). granted_by/grant_time are always fixed
server-side to the caller and server time. serviceName/ operatorEndpoint
(ADR-0029/0030) are optional - pass "" for either to leave it unset;
set both to also register this ServiceAccount as a cataloged/activatable
service reachable by name (InitializeServiceCatalog, Project Service's
EnableService). serviceGroup (ADR-0098) is optional too: the service
this ServiceAccount belongs to, whose group receives the service's
self-granted RoleBindings; unlike serviceName it may be shared by several
ServiceAccounts, such as one per workload cluster.

### `Client.RemovePrincipalFromOrganization`

```go
func (c *Client) RemovePrincipalFromOrganization(ctx context.Context, organizationID, principalID string) (int32, error)
```

RemovePrincipalFromOrganization removes the user's RoleBindings and group
memberships from every Project the Organization owns (ADR-0139) and returns
how many Projects changed. Organization Service calls it when it excludes a
member; trusted system services only. Idempotent.

### `Client.RevokeOperator`

```go
func (c *Client) RevokeOperator(ctx context.Context, userID string) error
```

RevokeOperator revokes userID's Platform Operator status. Rejected
server-side if it would leave zero registered Operators.

### `Client.RevokeTrustedSystemService`

```go
func (c *Client) RevokeTrustedSystemService(ctx context.Context, serviceAccountID string) error
```

RevokeTrustedSystemService revokes trust for the given ServiceAccount.
Idempotent: revoking an unregistered service_account_id is a no-op.

### `Client.RotateServiceAccountSecret`

```go
func (c *Client) RotateServiceAccountSecret(ctx context.Context, serviceAccountID string) (*iamv1.RotateServiceAccountSecretResponse, error)
```

RotateServiceAccountSecret reissues the given ServiceAccount's Hydra
client_secret. Works for any ServiceAccount, not only ones under the
internal Project (ADR-0043).

### `Client.SeedIAMPermissions`

```go
func (c *Client) SeedIAMPermissions(ctx context.Context) (*iamv1.SeedIAMPermissionsResponse, error)
```

SeedIAMPermissions registers IAM's own permission_keys and grants them to
the Owner basic role. Takes no parameters by design (ADR-0022 Decision 4):
the additional read/write permission_keys and idempotency behavior are fixed
server-side.

### `Client.SetIdentityProviderEnabled`

```go
func (c *Client) SetIdentityProviderEnabled(ctx context.Context, id string, enabled bool) (*iamv1.IdentityProvider, error)
```

SetIdentityProviderEnabled enables or disables a login IdP (source=config
rows included). Disabling the last enabled IdP is FailedPrecondition.

### `Client.SetOperatorNotificationRecipient`

```go
func (c *Client) SetOperatorNotificationRecipient(ctx context.Context, serviceAccountID string, receives bool) error
```

SetOperatorNotificationRecipient turns delivery of OPERATOR-scope
notifications to the given trusted ServiceAccount on or off (ADR-0126),
so an event-driven automation running as that ServiceAccount is delivered
the same events a human Operator is. Idempotent. A human Operator only:
a service account cannot enrol itself.

### `Client.UpdateIdentityProvider`

```go
func (c *Client) UpdateIdentityProvider(ctx context.Context, req *iamv1.UpdateIdentityProviderRequest) (*iamv1.IdentityProvider, error)
```

UpdateIdentityProvider edits a source=api login IdP. An empty
ClientSecret keeps the stored secret; source=config rows are rejected with
FailedPrecondition.

### `Client.WhoAmI`

```go
func (c *Client) WhoAmI(ctx context.Context) (*iamv1.WhoAmIResponse, error)
```

WhoAmI returns the caller's own User ID and whether they are a Platform
Operator (ADR-0023).

### `Client.WithdrawAccessRequest`

```go
func (c *Client) WithdrawAccessRequest(ctx context.Context, accessRequestID string) (*iamv1.AccessRequest, error)
```

WithdrawAccessRequest withdraws the caller's own still-pending access
request identified by accessRequestID.

