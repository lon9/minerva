# Package manifest

```go
import "github.com/lon9/minerva/sdk/go/manifest"
```

Package manifest loads and validates declarative apply manifests (ADR-0130):
multi-document YAML of apiVersion/kind/metadata/spec, where spec is checked
against the kind's protobuf Create request.

## Constants

```go
const (
	// DefaultWaitTimeout bounds the wait on one dependency edge (ADR-0130
	// decision 14); the slowest measured edge (Topic to ACTIVE) took ~7s.
	DefaultWaitTimeout = 60 * time.Second
	// DefaultPollInterval is how often a pending dependency is looked up.
	DefaultPollInterval = 500 * time.Millisecond
)
const ManagedByLabel = "paas.dev/managed-by"
```

ManagedByLabel is the one label key a resource accepts. The SDK keeps its
own copy because it must not import server packages (pkg/managedlabel.Key).

## Functions

### `CheckStructure`

```go
func CheckStructure(r io.Reader) error
```

CheckStructure checks what can be said about a manifest whose values are
not known yet: the kinds and the names of the fields, not what they hold.
A template is checked with it before it has its parameter values; Parse is
the check of a manifest that is to be applied.

### `CreateRequest`

```go
func CreateRequest(res Resolved, refIDs map[string]string) (proto.Message, error)
```

CreateRequest builds the Create request for a declared resource: the spec
plus the identity (name), scope (project, environment) and reference ids
that the manifest keeps out of spec. refIDs maps each refs key to the id of
the resource it points at. The declared spec is not modified.

### `DefaultManager`

```go
func DefaultManager(rs []Resolved) (string, error)
```

DefaultManager is the manager used when none is given: one identifier per
Project, so two Projects that apply the same manifest never share a mark.
It fails when rs spans several Projects, because there is no single default.

### `ExportProject`

```go
func ExportProject(ctx context.Context, r LiveReader, projectRef, environment string) (doc []byte, warnings []string, err error)
```

ExportProject renders a Project's live resources as a multi-document
manifest that `apply` reads back. environment, when set, limits the export
to that Environment and what lives in it; the Project-level Secrets, Topics,
Subscriptions and Buckets are then left out.

A resource that cannot be written as a manifest (a custom domain whose
Application is gone) is skipped and reported in warnings. A failure to
read anything aborts the export, so a partial Project is never presented as
complete.

### `ExportResource`

```go
func ExportResource(kind Kind, live proto.Message, meta Metadata, refs map[string]string) ([]byte, error)
```

ExportResource renders a live resource as one manifest document, the inverse
of Parse: applying the result to the same scope changes nothing.

spec carries the fields the kind's Create request shares with the live
resource, minus identity and scope (those are metadata) and minus outputs
such as ids, status and etag, which the Create request does not have.
meta supplies the names the live resource only holds as ids (project,
environment); refs maps each refs key to the referenced resource's name.
Secret values are never exported: a Config only references secrets by name
and version.

### `IsServiceNotEnabled`

```go
func IsServiceNotEnabled(err error) bool
```

IsServiceNotEnabled reports whether err is a service's refusal because the
Project has not enabled it (ADR-0100). Such a service holds no resources,
so a reader may treat it as empty; any other failure is still a failure.

### `LatestConfigRevision`

```go
func LatestConfigRevision(revs []*configv1.ConfigRevision, configName string) *configv1.ConfigRevision
```

LatestConfigRevision returns the highest revision of configName, nil when
there is none. Revisions compare numerically ("app-10" is after "app-9").

### `PlanHash`

```go
func PlanHash(p Plan) (string, error)
```

PlanHash identifies what a plan would do: the declared resources and, for
those that would change, the live values being changed. Two plans with the
same hash make the same writes. It does not cover warnings, server managed
fields such as etag, or whether a referenced Secret has a version.

### `SameGrants`

```go
func SameGrants(shown Plan) func(Plan) error
```

SameGrants is an ApplyOptions.ConfirmPlan that refuses a plan giving other
access than shown, the one a person confirmed.

### `ServicesFor`

```go
func ServicesFor(rs []Resolved) []string
```

ServicesFor lists, in name order, the services applying rs calls. Some of
them may be always on; the caller compares with what a Project can enable.

### `UpdateRequest`

```go
func UpdateRequest(res Resolved, live proto.Message, change Change) (proto.Message, error)
```

UpdateRequest builds the Update request that applies change.Paths from the
declaration to the live resource. Only those paths are sent, with the live
etag so a concurrent change fails with ABORTED instead of being overwritten.

## Types

### `Action`

```go
type Action string
```

Action is what apply must do to bring one resource in line with its
declaration.

```go
const (
	ActionNone    Action = "none"
	ActionCreate  Action = "create"
	ActionUpdate  Action = "update"
	ActionReplace Action = "replace"
)
const ActionDelete Action = "delete"
```

ActionDelete is a resource that apply --prune removes (ADR-0130 decision
16).

### `ApplyOptions`

```go
type ApplyOptions struct {
	// AllowReplace permits deleting and recreating a resource whose
	// immutable field changed. Without it Apply refuses before any change.
	AllowReplace bool
	// WaitTimeout bounds the wait for one dependency to become ACTIVE.
	WaitTimeout  time.Duration
	PollInterval time.Duration
	// Prune deletes the resources the manager marked that the manifest no longer
	// declares, once everything else has been applied (ADR-0130 decision 16).
	Prune bool
	// PruneEnvironments also prunes Environments (needs Prune).
	PruneEnvironments bool
	// ForcePrune lifts the limit on deleting more than half of the managed
	// resources.
	ForcePrune bool
	// Marking records the manager label on what apply writes (ADR-0130
	// decision 16); the zero value writes no label.
	Marking Marking
	// ConfirmPlan, when set, is given the plan Apply built itself, before the
	// first write. An error stops the run with nothing changed, so a caller
	// can refuse a plan that differs from the one a person confirmed.
	ConfirmPlan func(Plan) error
	// BeforeResource, when set, is asked before each resource is started. An
	// error ends the run: this and the later resources are skipped.
	BeforeResource func(Resolved) error
	// OnOutcome, when set, is told each Outcome as soon as it is known.
	OnOutcome func(Outcome)
}
```

ApplyOptions tunes Apply.

### `Change`

```go
type Change struct {
	Action Action
	// Paths are the leaf field paths (snake_case, dotted) to send as the
	// update mask. For ActionReplace they are the mutable differences that
	// would be lost with the old resource.
	Paths []string
	// Immutable are the paths whose declared value differs from an
	// immutable field of the live resource; only a replacement can apply them.
	Immutable []string
}
```

Change is the outcome of comparing a declaration with the live resource.

### `Compare`

```go
func Compare(desired, actual proto.Message) (Change, error)
```

Compare diffs the declared spec (a Create request) against the live
resource, nil when it does not exist yet.

Only fields the manifest declares are compared. A field is matched to the
resource's field of the same name; one the resource lacks (identity and
scope fields) is skipped. Without a record of what the manifest wrote, a
zero scalar counts as not declared, because proto3 scalars carry no presence
(CompareDeclared lifts this). Repeated and map fields are compared whole.

### `CompareDeclared`

```go
func CompareDeclared(desired, actual proto.Message, declared map[string]bool) (Change, error)
```

CompareDeclared is Compare for a manifest resource: declared
(Resource.Declared) names the field paths the manifest wrote, so a zero
value written on purpose ("highAvailability: false") counts as declared and
is reset on the resource.

### `ClientExecutor`

```go
type ClientExecutor struct {
	Project     *project.Client
	Application *application.Client
	Function    *function.Client
	Database    *database.Client
	KV          *kv.Client
	PubSub      *pubsub.Client
	Storage     *storage.Client
	Routing     *routing.Client
	Config      *config.Client
	Secret      *secret.Client
	Build       *build.Client
	Releases    *release.Client
	IAM         *iam.Client
	// BuildWait and BuildPoll bound the wait for the Build of an external
	// image; zero uses the defaults.
	BuildWait time.Duration
	BuildPoll time.Duration
}
```

ClientExecutor is the Executor backed by the SDK clients.

### `ClientExecutor.Create`

```go
func (x ClientExecutor) Create(ctx context.Context, req proto.Message) (err error)
```

Create sends a request built by CreateRequest to the service of its type.

### `ClientExecutor.Delete`

```go
func (x ClientExecutor) Delete(ctx context.Context, res Resolved, live proto.Message) (err error)
```

Delete removes live for a replacement.

### `ClientExecutor.Release`

```go
func (x ClientExecutor) Release(ctx context.Context, res Resolved, applicationID string, spec ReleaseSpec) error
```

Release implements ReleaseExecutor: it reuses a succeeded Build of the same
external image or triggers one, waits for it, then creates the Release and
promotes it. A Release left unpromoted by a failure stays so: the next apply
creates and promotes another.

### `ClientExecutor.Update`

```go
func (x ClientExecutor) Update(ctx context.Context, req proto.Message) (err error)
```

Update sends a request built by UpdateRequest to the service of its type.

### `ClientFinder`

```go
type ClientFinder struct {
	Project     *project.Client
	Application *application.Client
	Function    *function.Client
	Database    *database.Client
	KV          *kv.Client
	PubSub      *pubsub.Client
	Storage     *storage.Client
	Routing     *routing.Client
	Config      *config.Client
	Secret      *secret.Client
	Build       *build.Client
	Release     *release.Client
	IAM         *iam.Client
	Workspace   *workspace.Client
}
```

ClientFinder is the Finder backed by the SDK clients. Names are matched
client-side from List responses, so no SDK call needs a name argument.

### `ClientFinder.CurrentRelease`

```go
func (f ClientFinder) CurrentRelease(ctx context.Context, res Resolved, applicationID, activeReleaseID string) (*CurrentRelease, error)
```

CurrentRelease implements ReleaseFinder. The image is that of the Build
the Release runs. The status is not asked whether it was promoted: it lags
behind the Application's reference.

### `ClientFinder.DelegationRefusal`

```go
func (f ClientFinder) DelegationRefusal(ctx context.Context, projectID, serviceAccountID string) (string, error)
```

DelegationRefusal implements GrantReader.

### `ClientFinder.Find`

```go
func (f ClientFinder) Find(ctx context.Context, res Resolved, refIDs map[string]string) (proto.Message, error)
```

### `ClientFinder.List`

```go
func (f ClientFinder) List(ctx context.Context, kind Kind, projectID, environmentID string) ([]proto.Message, error)
```

List returns every live resource of kind in the scope, for apply --prune.

### `ClientFinder.ListWorkspaces`

```go
func (f ClientFinder) ListWorkspaces(ctx context.Context, projectID, environmentID string) ([]string, error)
```

ListWorkspaces implements Lister.

### `ClientFinder.RoleBindings`

```go
func (f ClientFinder) RoleBindings(ctx context.Context, projectID string) ([]*iamv1.RoleBinding, error)
```

RoleBindings implements GrantReader.

### `ClientFinder.Roles`

```go
func (f ClientFinder) Roles(ctx context.Context, projectID string) ([]*iamv1.Role, error)
```

Roles implements GrantReader.

### `ClientFinder.SecretVersions`

```go
func (f ClientFinder) SecretVersions(ctx context.Context, projectID, secretID string) ([]*secretv1.SecretVersion, error)
```

SecretVersions implements SecretVersionFinder.

### `ClientFinder.ServiceAccountPermissions`

```go
func (f ClientFinder) ServiceAccountPermissions(ctx context.Context, projectID, serviceAccountID string) ([]string, error)
```

ServiceAccountPermissions implements GrantReader.

### `ClientFinder.ServiceAccounts`

```go
func (f ClientFinder) ServiceAccounts(ctx context.Context, projectID string) ([]*iamv1.ServiceAccount, error)
```

ServiceAccounts implements GrantReader.

### `ClientFinder.WorkloadBindings`

```go
func (f ClientFinder) WorkloadBindings(ctx context.Context, projectID, serviceAccountID string) ([]*iamv1.WorkloadIdentityBinding, error)
```

WorkloadBindings implements GrantReader.

### `ClientReader`

```go
type ClientReader struct {
	Project     *project.Client
	Application *application.Client
	Function    *function.Client
	Database    *database.Client
	KV          *kv.Client
	PubSub      *pubsub.Client
	Storage     *storage.Client
	Routing     *routing.Client
	Config      *config.Client
	Secret      *secret.Client
}
```

ClientReader is the LiveReader backed by the SDK clients.

### `ClientReader.Applications`

```go
func (c ClientReader) Applications(ctx context.Context, p, e string) ([]*applicationv1.Application, error)
```

### `ClientReader.Buckets`

```go
func (c ClientReader) Buckets(ctx context.Context, p string) ([]*storagev1.Bucket, error)
```

### `ClientReader.ConfigRevisions`

```go
func (c ClientReader) ConfigRevisions(ctx context.Context, p, e string) ([]*configv1.ConfigRevision, error)
```

### `ClientReader.CustomDomains`

```go
func (c ClientReader) CustomDomains(ctx context.Context, p string) ([]*routingv1.CustomDomain, error)
```

### `ClientReader.Databases`

```go
func (c ClientReader) Databases(ctx context.Context, p, e string) ([]*databasev1.Database, error)
```

### `ClientReader.Environments`

```go
func (c ClientReader) Environments(ctx context.Context, projectID string) ([]*projectv1.Environment, error)
```

### `ClientReader.Functions`

```go
func (c ClientReader) Functions(ctx context.Context, p, e string) ([]*functionv1.Function, error)
```

### `ClientReader.Jobs`

```go
func (c ClientReader) Jobs(ctx context.Context, p, e string) ([]*applicationv1.Job, error)
```

### `ClientReader.KVStores`

```go
func (c ClientReader) KVStores(ctx context.Context, p, e string) ([]*kvv1.KVStore, error)
```

### `ClientReader.Projects`

```go
func (c ClientReader) Projects(ctx context.Context) ([]*projectv1.Project, error)
```

### `ClientReader.Secrets`

```go
func (c ClientReader) Secrets(ctx context.Context, p string) ([]*secretv1.Secret, error)
```

### `ClientReader.Subscriptions`

```go
func (c ClientReader) Subscriptions(ctx context.Context, p, topicID string) ([]*pubsubv1.Subscription, error)
```

### `ClientReader.Topics`

```go
func (c ClientReader) Topics(ctx context.Context, p string) ([]*pubsubv1.Topic, error)
```

### `ClientReader.Volumes`

```go
func (c ClientReader) Volumes(ctx context.Context, p, e string) ([]*applicationv1.Volume, error)
```

### `CurrentRelease`

```go
type CurrentRelease struct {
	Image     string
	ConfigRef string
}
```

CurrentRelease is what an Application runs: the Release it points at.

### `DeletingError`

```go
type DeletingError struct {
	Kind Kind
	Name string
}
```

DeletingError reports a declared resource that exists only until its
deletion finishes. It can be neither updated nor left as "unchanged",
and its name is not free to create again.

### `DeletingError.Error`

```go
func (e *DeletingError) Error() string
```

### `Entry`

```go
type Entry struct {
	Resolved Resolved
	// Live is the resource as it exists now, nil when it does not.
	Live   proto.Message
	Change Change
	// Release is the planned change of the image an Application runs, nil
	// when it has no declared release or already runs the image.
	Release  *ReleaseChange
	Warnings []string
	// Grants describes the access an IAM kind gives, or a changed workload inherits
	// from a Workload Identity (ADR-0180). It is part of Warnings too, and of
	// the plan hash.
	Grants []string

	// Has unexported fields.
}
```

Entry is the planned outcome for one declared resource.

### `EnvironmentNotEmptyError`

```go
type EnvironmentNotEmptyError struct {
	Environment string
	Children    []string
}
```

EnvironmentNotEmptyError refuses to prune an Environment that holds
resources the manager does not own: deleting it would take them along.

### `EnvironmentNotEmptyError.Error`

```go
func (e *EnvironmentNotEmptyError) Error() string
```

### `Executor`

```go
type Executor interface {
	Create(ctx context.Context, req proto.Message) error
	Update(ctx context.Context, req proto.Message) error
	// Delete removes live, the existing counterpart of res, for a replacement.
	Delete(ctx context.Context, res Resolved, live proto.Message) error
}
```

Executor performs the writes of an apply. Reads go through the Finder.

### `FieldDoc`

```go
type FieldDoc struct {
	Name string `json:"name"`
	// Type is a scalar kind, "message", "enum" or "map<key,value>".
	Type     string `json:"type"`
	Repeated bool   `json:"repeated,omitempty"`
	// Values lists the accepted names of an enum field.
	Values []string `json:"values,omitempty"`
	// Immutable fields can only change by replacing the resource.
	Immutable bool `json:"immutable,omitempty"`
	// Required fields must be written.
	Required bool `json:"required,omitempty"`
	// Description is the proto's own (paas.mcp.v1.field) text: units, defaults,
	// constraints. It is read from the descriptor, so it cannot drift.
	Description string     `json:"description,omitempty"`
	Fields      []FieldDoc `json:"fields,omitempty"`
}
```

FieldDoc describes one field a manifest may write under spec, named as the
YAML spells it (lowerCamelCase).

### `Finder`

```go
type Finder interface {
	// Find returns the live resource, or nil when it does not exist (also when
	// its Environment or a referenced parent is still pending creation).
	// refIDs maps each refs key to the id of the resource it points at.
	Find(ctx context.Context, res Resolved, refIDs map[string]string) (proto.Message, error)
}
```

Finder reads the live counterpart of a declared resource.

### `AbsentWhenDisabled`

```go
func AbsentWhenDisabled(f Finder) Finder
```

AbsentWhenDisabled reads a service that the Project has not enabled as
"no such resource": a plan may use such a service, and applying it after
enabling the service creates the resource. Any other read failure still
fails. The returned Finder reads releases and Secret versions when f does.

### `GrantReader`

```go
type GrantReader interface {
	ServiceAccounts(ctx context.Context, projectID string) ([]*iamv1.ServiceAccount, error)
	Roles(ctx context.Context, projectID string) ([]*iamv1.Role, error)
	RoleBindings(ctx context.Context, projectID string) ([]*iamv1.RoleBinding, error)
	WorkloadBindings(ctx context.Context, projectID, serviceAccountID string) ([]*iamv1.WorkloadIdentityBinding, error)
	// ServiceAccountPermissions are the keys IAM resolves for the
	// ServiceAccount in the Project, Groups included, sorted.
	ServiceAccountPermissions(ctx context.Context, projectID, serviceAccountID string) ([]string, error)
	// DelegationRefusal is why IAM would not let the caller bind a workload to
	// the ServiceAccount, or "" when it would.
	DelegationRefusal(ctx context.Context, projectID, serviceAccountID string) (string, error)
}
```

GrantReader is implemented by a Finder that can read what is already
granted, which the plan of an IAM kind reports.

### `Kind`

```go
type Kind string
```

Kind is a manifest resource kind (ADR-0130 decision 10).

```go
const (
	KindEnvironment  Kind = "Environment"
	KindApplication  Kind = "Application"
	KindFunction     Kind = "Function"
	KindJob          Kind = "Job"
	KindVolume       Kind = "Volume"
	KindDatabase     Kind = "Database"
	KindKV           Kind = "KVStore"
	KindTopic        Kind = "Topic"
	KindSubscription Kind = "Subscription"
	KindBucket       Kind = "Bucket"
	KindCustomDomain Kind = "CustomDomain"
	KindConfig       Kind = "Config"
	KindSecret       Kind = "Secret"

	// The IAM kinds (ADR-0180).
	KindServiceAccount          Kind = "ServiceAccount"
	KindRole                    Kind = "Role"
	KindRoleBinding             Kind = "RoleBinding"
	KindWorkloadIdentityBinding Kind = "WorkloadIdentityBinding"
)
func (k Kind) DeleteNeedsName() bool
```

DeleteNeedsName reports whether deleting a resource of this kind is
confirmed by typing its name: the data-bearing kinds, and an Environment,
which takes its Config, Secrets and everything inside with it.

### `Kind.GrantsAccess`

```go
func (k Kind) GrantsAccess() bool
```

GrantsAccess reports whether resources of this kind decide who may do what.

### `Kind.HoldsData`

```go
func (k Kind) HoldsData() bool
```

HoldsData reports whether deleting a resource of this kind loses stored
data, so that replacing it needs extra confirmation.

### `KindDoc`

```go
type KindDoc struct {
	Kind Kind `json:"kind"`
	// Summary says what the kind is for, so a design can choose between kinds
	// that would all pass validation.
	Summary string `json:"summary"`
	// Scope is "environment" (metadata.environment applies) or "project".
	Scope string `json:"scope"`
	// Name states the rule metadata.name must satisfy.
	Name string `json:"name"`
	// Spec lists the writable spec fields.
	Spec []FieldDoc `json:"spec"`
	// Reserved maps spec fields that must not be written to the reason.
	Reserved map[string]string `json:"reserved,omitempty"`
	Refs     map[string]Kind   `json:"refs,omitempty"`
	// RefsNote says where refs is written, for kinds that have any.
	RefsNote  string     `json:"refsNote,omitempty"`
	RefGroups [][]string `json:"refGroups,omitempty"`
	// Release describes the release block of a document that may carry one
	// (Application), which sits beside spec, not under it.
	Release *ReleaseDoc `json:"release,omitempty"`
}
```

KindDoc describes one manifest kind: what its documents may contain.

### `DescribeKinds`

```go
func DescribeKinds() []KindDoc
```

DescribeKinds returns the description of every kind, sorted by kind. It is
derived from the same tables Parse validates against, so it cannot drift.

### `Lister`

```go
type Lister interface {
	List(ctx context.Context, kind Kind, projectID, environmentID string) ([]proto.Message, error)
	// ListWorkspaces returns the names of the Environment's Workspaces. They are
	// not a manifest kind, but they go with the Environment.
	ListWorkspaces(ctx context.Context, projectID, environmentID string) ([]string, error)
}
```

Lister enumerates the live resources of one kind in a scope. environmentID
is empty for a project-scoped kind.

### `LiveReader`

```go
type LiveReader interface {
	Lookup
	Applications(ctx context.Context, projectID, environmentID string) ([]*applicationv1.Application, error)
	Functions(ctx context.Context, projectID, environmentID string) ([]*functionv1.Function, error)
	Jobs(ctx context.Context, projectID, environmentID string) ([]*applicationv1.Job, error)
	Volumes(ctx context.Context, projectID, environmentID string) ([]*applicationv1.Volume, error)
	Databases(ctx context.Context, projectID, environmentID string) ([]*databasev1.Database, error)
	KVStores(ctx context.Context, projectID, environmentID string) ([]*kvv1.KVStore, error)
	ConfigRevisions(ctx context.Context, projectID, environmentID string) ([]*configv1.ConfigRevision, error)
	Topics(ctx context.Context, projectID string) ([]*pubsubv1.Topic, error)
	Subscriptions(ctx context.Context, projectID, topicID string) ([]*pubsubv1.Subscription, error)
	Buckets(ctx context.Context, projectID string) ([]*storagev1.Bucket, error)
	CustomDomains(ctx context.Context, projectID string) ([]*routingv1.CustomDomain, error)
	Secrets(ctx context.Context, projectID string) ([]*secretv1.Secret, error)
}
```

LiveReader lists the live resources an export reads. It embeds Lookup,
so projects and environments are found the way apply finds them.

### `Lookup`

```go
type Lookup interface {
	Projects(ctx context.Context) ([]*projectv1.Project, error)
	Environments(ctx context.Context, projectID string) ([]*projectv1.Environment, error)
}
```

Lookup is the read side the resolver needs. ProjectLookup adapts the SDK
client; tests use a fake.

### `Marking`

```go
type Marking struct {
	// Manager is the identifier written as the label value. Empty turns
	// marking off.
	Manager string
	Adopt   bool
}
```

Marking decides which resources apply records as its own by writing the
reserved label paas.dev/managed-by (ADR-0130 decision 16). A resource it
created always carries the mark. One that already existed gets the mark only
with Adopt, because an implicit mark would put a resource made by hand on
the list that `apply --prune` deletes. A resource marked by another manager
is never taken over.

### `Marking.Apply`

```go
func (m Marking) Apply(res Resolved, live proto.Message) Resolved
```

Apply returns res with the manager label set in its spec when live (nil when
the resource does not exist yet) should carry it. The declared spec is not
modified. Labels are compared as a whole set, so the Update that follows
replaces them: the only key a resource can hold is the reserved one.

### `Metadata`

```go
type Metadata struct {
	Name        string
	Project     string
	Environment string
}
```

Metadata identifies a resource. Project and Environment may be empty in the
file and supplied (or overridden) by the caller.

### `MissingSecretVersion`

```go
type MissingSecretVersion struct {
	Secret  string
	Version int32
	// Exists reports whether the Secret itself exists.
	Exists bool
	// NextVersion is the number the next value added to the Secret gets. Adding
	// a value satisfies the reference only when it equals Version.
	NextVersion int32
}
```

MissingSecretVersion is a version a Config copies that cannot be read yet.

### `MissingSecretVersions`

```go
func MissingSecretVersions(ctx context.Context, f Finder, p Plan) ([]MissingSecretVersion, error)
```

MissingSecretVersions lists the Secret versions that the Configs p would
write refer to and that are not there, each once.

### `Outcome`

```go
type Outcome struct {
	Kind        Kind
	Name        string
	Environment string
	Status      Status
	// Message explains a pending outcome.
	Message string
	// Err is set for StatusFailed.
	Err error
}
```

Outcome is the result for one declared resource.

### `Plan`

```go
type Plan struct {
	Entries []Entry
	// Prune is what apply --prune would delete, nil without --prune.
	Prune []PruneEntry
	Notes []string
}
```

Plan is what apply would do, in dependency order.

### `BuildPlan`

```go
func BuildPlan(ctx context.Context, f Finder, rs []Resolved, mark Marking) (Plan, error)
```

BuildPlan compares every declared resource with its live counterpart.
rs must be in dependency order (see Order) so a reference to a resource of
the same manifest is planned before its referrer. A reference to a resource
that is declared but still to be created leaves its id empty; one that is
not declared must exist already.

### `Plan.EmptySecrets`

```go
func (p Plan) EmptySecrets() []SecretRef
```

EmptySecrets are the Secrets that have to be given a value before the plan
can be applied in full.

### `Plan.GrantLines`

```go
func (p Plan) GrantLines() []string
```

GrantLines are the access p gives, one line per grant.

### `Plan.HasChanges`

```go
func (p Plan) HasChanges() bool
```

HasChanges reports whether apply would do anything.

### `Plan.Summary`

```go
func (p Plan) Summary() map[Action]int
```

Summary counts entries per action.

### `Plan.WithPrune`

```go
func (p Plan) WithPrune(pp PrunePlan) Plan
```

WithPrune returns p listing pp's deletions.

### `Plan.WriteJSON`

```go
func (p Plan) WriteJSON(w io.Writer) error
```

WriteJSON prints the plan for tools.

### `Plan.WriteTable`

```go
func (p Plan) WriteTable(w io.Writer) error
```

WriteTable prints the plan for a person.

### `ProjectLookup`

```go
type ProjectLookup struct{ Client *project.Client }
```

ProjectLookup adapts the SDK project client to Lookup.

### `ProjectLookup.Environments`

```go
func (l ProjectLookup) Environments(ctx context.Context, projectID string) ([]*projectv1.Environment, error)
```

### `ProjectLookup.Projects`

```go
func (l ProjectLookup) Projects(ctx context.Context) ([]*projectv1.Project, error)
```

### `PruneEntry`

```go
type PruneEntry struct {
	// Resolved carries the kind, name and scope ids that Executor.Delete needs.
	Resolved Resolved
	Live     proto.Message
	// Children names the resources ("Kind/name") that go with an Environment,
	// all of them marked by the same manager. Empty for every other kind.
	Children []string
}
```

PruneEntry is a live resource apply --prune would delete.

### `PruneLimitError`

```go
type PruneLimitError struct{ Delete, Managed int }
```

PruneLimitError stops a prune that would delete more than half of what the
manager owns, which is what an empty or truncated manifest looks like.

### `PruneLimitError.Error`

```go
func (e *PruneLimitError) Error() string
```

### `PruneOptions`

```go
type PruneOptions struct {
	// Environments also deletes Environments the manager marked that the
	// manifest does not touch (--prune-environments).
	Environments bool
}
```

PruneOptions selects what BuildPrune scans beyond the prunable kinds.

### `PrunePlan`

```go
type PrunePlan struct {
	Entries []PruneEntry
	// Managed counts every live resource of a prunable kind that carries the
	// manager's mark in the scanned scopes, declared or not.
	Managed int
}
```

PrunePlan is what apply --prune would delete, in deletion order.

### `BuildPrune`

```go
func BuildPrune(ctx context.Context, f Finder, rs []Resolved, mark Marking, opts PruneOptions) (PrunePlan, error)
```

BuildPrune lists the resources of the scopes rs touches and returns the ones
marked with mark.Manager that rs does not declare. Resources without a mark,
or marked by another manager, are never candidates.

### `PrunePlan.CheckLimit`

```go
func (p PrunePlan) CheckLimit(force bool) error
```

CheckLimit returns a *PruneLimitError when more than half of the managed
resources would go and force is off.

### `ReleaseChange`

```go
type ReleaseChange struct {
	From string `json:"from,omitempty"` // empty when nothing is released yet
	To   string `json:"to"`
	// ConfigRevision is the revision the release runs, empty when it names no
	// Config or the revision is only written by this plan. It is part of the
	// plan's identity: a newer revision is a different release.
	ConfigRevision string `json:"configRevision,omitempty"`
}
```

ReleaseChange is a planned change of the image an Application runs.

### `ReleaseDoc`

```go
type ReleaseDoc struct {
	Fields []FieldDoc `json:"fields"`
	Note   string     `json:"note"`
}
```

ReleaseDoc describes the release block of an Application: the image it runs.

### `ReleaseExecutor`

```go
type ReleaseExecutor interface {
	// Release creates a Release of spec and promotes it.
	Release(ctx context.Context, res Resolved, applicationID string, spec ReleaseSpec) error
}
```

ReleaseExecutor is implemented by an Executor that can start a Release.

### `ReleaseFinder`

```go
type ReleaseFinder interface {
	// CurrentRelease returns the Release the Application points at
	// (activeReleaseID), nil when it points at none or that one failed. A
	// Release that was created and never promoted is not it.
	CurrentRelease(ctx context.Context, res Resolved, applicationID, activeReleaseID string) (*CurrentRelease, error)
}
```

ReleaseFinder is implemented by a Finder that can read the current Release.

### `ReleaseSpec`

```go
type ReleaseSpec struct {
	// Image is the external image reference, pinned by digest (ADR-0088).
	Image string
	// ConfigRef names a Config of the Environment in a manifest; apply runs the
	// Release on the Config's newest revision, so it is resolved to that
	// revision's name before comparing or releasing. Empty means none.
	ConfigRef string
	// Rollout is optional; the server defaults to a rolling update.
	Rollout *releasev1.RolloutStrategy
	// Container is how the image runs (port, command, env, probes). A web
	// Application needs its port here; it is not compared against the current
	// Release, so changing it alone does not produce a new Release.
	Container *releasev1.Container
}
```

ReleaseSpec is an Application's declared release (ADR-0130 decision 15):
a digest-pinned external image, run as a new Release when it differs from
the current one and promoted so it takes the Application's traffic. Builds
from source are not declared here.

### `ReplaceNotAllowedError`

```go
type ReplaceNotAllowedError struct {
	// Resources are "Kind name" entries.
	Resources []string
}
```

ReplaceNotAllowedError reports resources that need a replacement when
ApplyOptions.AllowReplace is off. Nothing was changed.

### `ReplaceNotAllowedError.Error`

```go
func (e *ReplaceNotAllowedError) Error() string
```

### `Resolved`

```go
type Resolved struct {
	Resource
	ProjectID     string
	EnvironmentID string
	// EnvironmentPending is set when the Environment does not exist yet
	// but the same manifest declares it; EnvironmentID is then empty until
	// apply creates it.
	EnvironmentPending bool
}
```

Resolved is a Resource with its scope turned into ids.

### `Resolve`

```go
func Resolve(ctx context.Context, lk Lookup, rs []Resource, over Scope) ([]Resolved, error)
```

Resolve turns metadata.project / metadata.environment (after applying
overrides) into ids. Project is matched by id or by name; names are unique
within an Organization, so a name shared across Organizations is reported as
ambiguous and the id must be given. Every problem is reported at once.

### `Resource`

```go
type Resource struct {
	Kind     Kind
	Metadata Metadata
	Spec     proto.Message
	// Refs names the resources this one points at (key per kind, see
	// kindSpec.refs), instead of ids in spec.
	Refs map[string]string
	// Release is an Application's declared release, nil when none.
	Release *ReleaseSpec
	// Declared holds the spec field paths (snake_case, dotted) the manifest
	// wrote, including zero values such as "false", which the parsed Spec
	// cannot distinguish from "not written". Compare uses it to reset a field.
	Declared map[string]bool
	// Document is the 1-based position in the source, for error messages.
	Document int
}
```

Resource is one validated manifest document. Spec is the kind's Create
request with identity and scope fields left unset.

### `ApplyEnvironment`

```go
func ApplyEnvironment(rs []Resource, environment string) ([]Resource, error)
```

ApplyEnvironment returns a copy of rs with every Environment-scoped resource
moved to environment, as a request's override does when it is resolved. It
refuses resources that the override makes identical. Ordering and references
go by Metadata, so this has to happen before Order.

### `Order`

```go
func Order(rs []Resource) ([]Resource, error)
```

Order returns the resources sorted so every resource comes after the ones
it depends on (ADR-0130 decision 14). Dependencies are the refs plus an
implicit one from each environment-scoped resource to the Environment
it lives in. A dependency not declared in the manifest is taken to exist
already and adds no edge. Resources with no ordering between them keep their
document order.

### `Parse`

```go
func Parse(r io.Reader) ([]Resource, error)
```

Parse reads every document in r. Empty documents are skipped. All invalid
documents are reported together, each prefixed with its position.

### `Result`

```go
type Result struct {
	Outcomes []Outcome
}
```

Result lists an Outcome per declared resource, in apply order.

### `Apply`

```go
func Apply(ctx context.Context, f Finder, x Executor, rs []Resolved, opts ApplyOptions) (Result, error)
```

Apply brings the cluster in line with rs, which must be in dependency
order (see Order). It plans first and refuses replacements that are not
allowed before touching anything. Each resource is then re-read just
before its write, so a change made since the plan is respected; a lost race
(AlreadyExists, ABORTED) re-plans that resource. A dependency that is not
ACTIVE within the wait ends the run as pending, and any failure stops it:
earlier writes are kept, never rolled back. The error is the first failure.

### `Scope`

```go
type Scope struct {
	Project     string
	Environment string
}
```

Scope carries caller overrides (CLI --project / --environment). A non-empty
value wins over the manifest file's metadata.

### `SecretRef`

```go
type SecretRef struct{ ProjectID, Name string }
```

SecretRef names a Secret of a Project.

### `SecretVersionFinder`

```go
type SecretVersionFinder interface {
	SecretVersions(ctx context.Context, projectID, secretID string) ([]*secretv1.SecretVersion, error)
}
```

SecretVersionFinder is implemented by a Finder that can read the versions of
a Secret (their states, never their values).

### `Status`

```go
type Status string
```

Status is what happened to one resource.

```go
const (
	StatusCreated   Status = "created"
	StatusUpdated   Status = "updated"
	StatusReplaced  Status = "replaced"
	StatusUnchanged Status = "unchanged"
	// StatusDeleted: removed by --prune.
	StatusDeleted Status = "deleted"
	// StatusPending: a dependency was not ACTIVE within the wait; rerun to converge.
	StatusPending Status = "pending"
	StatusFailed  Status = "failed"
	// StatusSkipped: not attempted because an earlier resource stopped the run.
	StatusSkipped Status = "skipped"
)
```

