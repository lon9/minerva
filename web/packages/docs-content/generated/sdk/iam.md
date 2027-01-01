# Package iam

```go
import "github.com/lon9/minerva/sdk/go/iam"
```

Package iam wraps the generated IamAdminService/IamAuthzService gRPC
stubs (docs/design/cli-sdk-design.md 8.1 章) with a 1:1, UX-free client:
no confirmation prompts, no output formatting, just proto-faithful methods plus
List* pagination hidden behind sdk/go/internal/paging iterators. The minerva CLI
(cli/pkg/iam) is the only place that layer of judgment belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.IAM field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds an iam.Client on top of an already-dialed connection
(paas.Client.Conn(), which has auth/interceptor plumbing already wired
- design doc 3-4 章). Callers never construct the generated stub clients
themselves.

### `Client.AddGroupMember`

```go
func (c *Client) AddGroupMember(ctx context.Context, groupID string, member *iamv1.Principal) error
```

AddGroupMember adds member (a User, ServiceAccount, or Group principal) to
the Group identified by groupID.

### `Client.ApproveAccessRequest`

```go
func (c *Client) ApproveAccessRequest(ctx context.Context, accessRequestID string) (*iamv1.AccessRequest, error)
```

ApproveAccessRequest approves accessRequestID, which grants the requester
the requested role in the Project. The decider is the caller.

### `Client.CheckPermission`

```go
func (c *Client) CheckPermission(ctx context.Context, projectID string, principal *iamv1.Principal, permissionKey string) (bool, error)
```

CheckPermission reports whether principal holds permissionKey within
projectID (iam_authz.proto's CheckPermission; mainly for CLI/SDK debugging
and audit use - design doc Phase 3 checklist).

### `Client.CheckPermissions`

```go
func (c *Client) CheckPermissions(ctx context.Context, projectID string, principal *iamv1.Principal, permissionKeys []string) (map[string]bool, error)
```

CheckPermissions batches CheckPermission over permissionKeys for the same
projectID/principal, returning a permission_key -> allowed map.

### `Client.CreateCustomRole`

```go
func (c *Client) CreateCustomRole(ctx context.Context, projectID, name string, permissionKeys []string, opts ...CreateCustomRoleOption) (*iamv1.Role, error)
```

CreateCustomRole creates a custom Role owned by projectID (basic/ predefined
roles are read-only - iam_admin.proto's comment on CreateCustomRole).

### `Client.CreateFunctionWorkloadIdentityBinding`

```go
func (c *Client) CreateFunctionWorkloadIdentityBinding(ctx context.Context, projectID, serviceAccountID, environmentID, functionID string) (*iamv1.WorkloadIdentityBinding, error)
```

CreateFunctionWorkloadIdentityBinding is CreateWorkloadIdentityBinding for
the Function functionID: the server verifies it belongs to projectID.

### `Client.CreateGroup`

```go
func (c *Client) CreateGroup(ctx context.Context, projectID, name string) (*iamv1.Group, error)
```

CreateGroup creates a Group owned by projectID.

### `Client.CreateJobWorkloadIdentityBinding`

```go
func (c *Client) CreateJobWorkloadIdentityBinding(ctx context.Context, projectID, serviceAccountID, environmentID, jobID string) (*iamv1.WorkloadIdentityBinding, error)
```

CreateJobWorkloadIdentityBinding is CreateWorkloadIdentityBinding for the
Job jobID: the server verifies it belongs to projectID. Every run of the Job
then exchanges its projected token for serviceAccountID's access token.

### `Client.CreateRoleBinding`

```go
func (c *Client) CreateRoleBinding(ctx context.Context, projectID string, principal *iamv1.Principal, roleID string) (*iamv1.RoleBinding, error)
```

CreateRoleBinding binds principal to roleID, scoped to projectID.

### `Client.CreateServiceAccount`

```go
func (c *Client) CreateServiceAccount(ctx context.Context, projectID, name string, opts ...CreateServiceAccountOption) (*iamv1.CreateServiceAccountResponse, error)
```

CreateServiceAccount creates a ServiceAccount owned by projectID. The
returned response's ClientSecret is shown only this once (iam_admin.proto
comment on CreateServiceAccountResponse) - the CLI (design doc 6.2 章)
is responsible for warning the user it won't be retrievable again. Pass
WithoutClientCredentials to skip issuing one.

### `Client.CreateWorkloadIdentityBinding`

```go
func (c *Client) CreateWorkloadIdentityBinding(ctx context.Context, projectID, serviceAccountID, environmentID, applicationID string) (*iamv1.WorkloadIdentityBinding, error)
```

CreateWorkloadIdentityBinding lets the Application applicationID running in
environmentID exchange its projected Kubernetes token for serviceAccountID's
access token. The server derives the K8s subject itself and verifies that
the Application belongs to projectID.

### `Client.DeleteCustomRole`

```go
func (c *Client) DeleteCustomRole(ctx context.Context, roleID string) error
```

DeleteCustomRole deletes the custom Role identified by roleID.

### `Client.DeleteGroup`

```go
func (c *Client) DeleteGroup(ctx context.Context, groupID string) error
```

DeleteGroup deletes the Group identified by groupID.

### `Client.DeleteMcpClient`

```go
func (c *Client) DeleteMcpClient(ctx context.Context, clientID string) error
```

DeleteMcpClient stops and removes one of the caller's MCP clients: calls
with the tokens it already has are refused within seconds, and the Tasks it
created are closed, which deletes what they own (ADR-0169).

### `Client.DeleteRoleBinding`

```go
func (c *Client) DeleteRoleBinding(ctx context.Context, roleBindingID string) error
```

DeleteRoleBinding deletes the RoleBinding identified by roleBindingID.

### `Client.DeleteServiceAccount`

```go
func (c *Client) DeleteServiceAccount(ctx context.Context, serviceAccountID string) error
```

DeleteServiceAccount deletes the ServiceAccount identified by
serviceAccountID.

### `Client.DeleteWorkloadIdentityBinding`

```go
func (c *Client) DeleteWorkloadIdentityBinding(ctx context.Context, bindingID string) error
```

DeleteWorkloadIdentityBinding removes the binding identified by bindingID.

### `Client.GetCurrentUser`

```go
func (c *Client) GetCurrentUser(ctx context.Context) (*iamv1.User, error)
```

GetCurrentUser returns the User for the caller's own credentials
(iam_admin.proto's GetCurrentUser).

### `Client.GetGroup`

```go
func (c *Client) GetGroup(ctx context.Context, groupID string) (*iamv1.Group, error)
```

GetGroup returns the Group identified by groupID.

### `Client.GetRole`

```go
func (c *Client) GetRole(ctx context.Context, roleID string) (*iamv1.Role, error)
```

GetRole returns the Role identified by roleID.

### `Client.GetServiceAccount`

```go
func (c *Client) GetServiceAccount(ctx context.Context, serviceAccountID string) (*iamv1.ServiceAccount, error)
```

GetServiceAccount returns the ServiceAccount identified by serviceAccountID.

### `Client.ListAccessRequests`

```go
func (c *Client) ListAccessRequests(ctx context.Context, projectID string) iter.Seq2[*iamv1.AccessRequest, error]
```

ListAccessRequests lazily iterates the Operator access requests for
projectID.

### `Client.ListEffectivePermissions`

```go
func (c *Client) ListEffectivePermissions(ctx context.Context, projectID string, principal *iamv1.Principal) ([]string, error)
```

ListEffectivePermissions returns every permission_key principal holds within
projectID.

### `Client.ListGroupMembers`

```go
func (c *Client) ListGroupMembers(ctx context.Context, groupID string) iter.Seq2[*iamv1.Principal, error]
```

ListGroupMembers lazily iterates every Principal that is a member of the
Group identified by groupID.

### `Client.ListGroups`

```go
func (c *Client) ListGroups(ctx context.Context, projectID string) iter.Seq2[*iamv1.Group, error]
```

ListGroups lazily iterates every Group owned by projectID.

### `Client.ListMcpClients`

```go
func (c *Client) ListMcpClients(ctx context.Context) ([]*iamv1.McpClient, error)
```

ListMcpClients returns the MCP clients the caller has consented to. A user
has few of them, so there is no paging.

### `Client.ListPermissions`

```go
func (c *Client) ListPermissions(ctx context.Context) ([]*iamv1.Permission, error)
```

ListPermissions returns every registered permission (the catalog custom
roles are built from). The catalog is not paginated.

### `Client.ListRoleBindings`

```go
func (c *Client) ListRoleBindings(ctx context.Context, projectID string) iter.Seq2[*iamv1.RoleBinding, error]
```

ListRoleBindings lazily iterates every RoleBinding scoped to projectID.

### `Client.ListRoles`

```go
func (c *Client) ListRoles(ctx context.Context, projectID string) iter.Seq2[*iamv1.Role, error]
```

ListRoles lazily iterates Roles. An empty projectID returns only the global
basic/predefined roles; a non-empty projectID additionally includes that
Project's custom roles (iam_admin.proto's comment on ListRolesRequest).

### `Client.ListServiceAccountPermissions`

```go
func (c *Client) ListServiceAccountPermissions(ctx context.Context, projectID, serviceAccountID string) (*iamv1.ListServiceAccountPermissionsResponse, error)
```

ListServiceAccountPermissions returns what the ServiceAccount may do in the
Project, through its own RoleBindings and its Groups'. What other Projects
give it is not included.

### `Client.ListServiceAccounts`

```go
func (c *Client) ListServiceAccounts(ctx context.Context, projectID string) iter.Seq2[*iamv1.ServiceAccount, error]
```

ListServiceAccounts lazily iterates every ServiceAccount owned by projectID.

### `Client.ListUsers`

```go
func (c *Client) ListUsers(ctx context.Context, organizationID string) iter.Seq2[*iamv1.User, error]
```

ListUsers lazily iterates the members of organizationID, hiding
page_token/page_size (design doc 8.1 章). Users outside that Organization are
never returned, and the caller must be a member of it.

### `Client.ListWorkloadIdentityBindings`

```go
func (c *Client) ListWorkloadIdentityBindings(ctx context.Context, projectID, serviceAccountID string) ([]*iamv1.WorkloadIdentityBinding, error)
```

ListWorkloadIdentityBindings returns every binding of serviceAccountID in
projectID, or every binding of the Project when serviceAccountID is empty.

### `Client.RejectAccessRequest`

```go
func (c *Client) RejectAccessRequest(ctx context.Context, accessRequestID string) (*iamv1.AccessRequest, error)
```

RejectAccessRequest rejects accessRequestID. The decider is the caller.

### `Client.RemoveGroupMember`

```go
func (c *Client) RemoveGroupMember(ctx context.Context, groupID string, member *iamv1.Principal) error
```

RemoveGroupMember removes member from the Group identified by groupID.

### `Client.RotateServiceAccountKey`

```go
func (c *Client) RotateServiceAccountKey(ctx context.Context, serviceAccountID string) (*iamv1.RotateServiceAccountKeyResponse, error)
```

RotateServiceAccountKey regenerates the Hydra client_secret for
serviceAccountID without recreating the ServiceAccount itself. Like
CreateServiceAccount, the new secret is returned only this once.

### `Client.UpdateCustomRole`

```go
func (c *Client) UpdateCustomRole(ctx context.Context, roleID, name string, permissionKeys []string, etag string) (*iamv1.Role, error)
```

UpdateCustomRole replaces the name and permission_keys of the custom Role
identified by roleID. etag is the one read from the Role; a stale one fails
with Aborted.

### `Client.UpdateCustomRolePermissions`

```go
func (c *Client) UpdateCustomRolePermissions(ctx context.Context, roleID string, permissionKeys []string, etag string) (*iamv1.Role, error)
```

UpdateCustomRolePermissions replaces the permission_keys of a custom Role
and keeps its name. etag is the one read from the Role.

### `CreateCustomRoleOption`

```go
type CreateCustomRoleOption func(*iamv1.CreateCustomRoleRequest)
```

CreateCustomRoleOption customises CreateCustomRole.

### `WithRoleLabels`

```go
func WithRoleLabels(labels map[string]string) CreateCustomRoleOption
```

WithRoleLabels sets the Role's labels. Only the reserved paas.dev/managed-by
is accepted.

### `CreateServiceAccountOption`

```go
type CreateServiceAccountOption func(*iamv1.CreateServiceAccountRequest)
```

CreateServiceAccountOption customises CreateServiceAccount.

### `WithServiceAccountLabels`

```go
func WithServiceAccountLabels(labels map[string]string) CreateServiceAccountOption
```

WithServiceAccountLabels sets the ServiceAccount's labels. Only the reserved
paas.dev/managed-by is accepted, and only with WithoutClientCredentials.

### `WithoutClientCredentials`

```go
func WithoutClientCredentials() CreateServiceAccountOption
```

WithoutClientCredentials creates the ServiceAccount without issuing a static
client_id/client_secret, for a workload that authenticates only through a
WorkloadIdentityBinding (ADR-0063 Decision 4). The response then carries no
ClientId or ClientSecret.

