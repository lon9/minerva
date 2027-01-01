package manifest

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	"github.com/lon9/minerva/sdk/go/application"
	"github.com/lon9/minerva/sdk/go/build"
	"github.com/lon9/minerva/sdk/go/config"
	"github.com/lon9/minerva/sdk/go/database"
	"github.com/lon9/minerva/sdk/go/function"
	"github.com/lon9/minerva/sdk/go/iam"
	"github.com/lon9/minerva/sdk/go/kv"
	"github.com/lon9/minerva/sdk/go/project"
	"github.com/lon9/minerva/sdk/go/pubsub"
	"github.com/lon9/minerva/sdk/go/release"
	"github.com/lon9/minerva/sdk/go/routing"
	"github.com/lon9/minerva/sdk/go/secret"
	"github.com/lon9/minerva/sdk/go/storage"
	"github.com/lon9/minerva/sdk/go/workspace"
)

// Finder reads the live counterpart of a declared resource.
type Finder interface {
	// Find returns the live resource, or nil when it does not exist (also when
	// its Environment or a referenced parent is still pending creation).
	// refIDs maps each refs key to the id of the resource it points at.
	Find(ctx context.Context, res Resolved, refIDs map[string]string) (proto.Message, error)
}

// ClientFinder is the Finder backed by the SDK clients. Names are matched
// client-side from List responses, so no SDK call needs a name argument.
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

func (f ClientFinder) Find(ctx context.Context, res Resolved, refIDs map[string]string) (proto.Message, error) {
	if res.EnvironmentPending {
		return nil, nil
	}
	name, p, e := res.Metadata.Name, res.ProjectID, res.EnvironmentID
	var (
		got proto.Message
		err error
	)
	switch res.Kind {
	case KindEnvironment:
		got, err = findIn(f.Project.ListEnvironments(ctx, p), name)
	case KindApplication:
		got, err = findIn(f.Application.ListApplications(ctx, p, e), name)
	case KindFunction:
		got, err = findIn(f.Function.ListFunctions(ctx, p, e), name)
	case KindJob:
		got, err = findIn(f.Application.ListJobs(ctx, p, e), name)
	case KindVolume:
		got, err = findIn(f.Application.ListVolumes(ctx, p, e), name)
	case KindDatabase:
		got, err = findIn(f.Database.ListDatabases(ctx, p, e), name)
	case KindKV:
		got, err = findIn(f.KV.ListKVStores(ctx, p, e), name)
	case KindTopic:
		got, err = findIn(f.PubSub.ListTopics(ctx, p), name)
	case KindSubscription:
		got, err = f.subscription(ctx, res, refIDs["topic"])
	case KindBucket:
		got, err = f.bucket(ctx, p, name)
	case KindCustomDomain:
		got, err = f.customDomain(ctx, p, name)
	case KindSecret:
		got, err = f.secret(ctx, p, name)
	case KindServiceAccount, KindRole, KindRoleBinding, KindWorkloadIdentityBinding:
		got, err = f.findGrant(ctx, res, refIDs)
	case KindConfig:
		var revs []*configv1.ConfigRevision
		if revs, err = collect(f.Config.ListConfigRevisions(ctx, p, e, name)); err == nil {
			if latest := LatestConfigRevision(revs, name); latest != nil {
				got = latest // assigned only when non-nil: a typed nil would not equal nil
			}
		}
	default:
		err = fmt.Errorf("unsupported kind %q", res.Kind)
	}
	if err != nil {
		return nil, fmt.Errorf("find %s %q: %w", res.Kind, name, err)
	}
	return got, nil
}

// LatestConfigRevision returns the highest revision of configName, nil when
// there is none. Revisions compare numerically ("app-10" is after "app-9").
func LatestConfigRevision(revs []*configv1.ConfigRevision, configName string) *configv1.ConfigRevision {
	var latest *configv1.ConfigRevision
	for _, r := range revs {
		if r.GetConfigName() == configName && (latest == nil || r.GetRevision() > latest.GetRevision()) {
			latest = r
		}
	}
	return latest
}

// hasName is a resource that carries a name.
type hasName interface {
	proto.Message
	GetName() string
}

// findIn drains seq and returns the one item called name. The result is an
// untyped nil when absent, so callers can test it against nil.
func findIn[T interface {
	hasName
	comparable
}](seq iter.Seq2[T, error], name string) (proto.Message, error) {
	items, err := collect(seq)
	if err != nil {
		return nil, err
	}
	found, err := findByName(items, name, T.GetName)
	if err != nil || isNil(found) {
		return nil, err
	}
	return found, nil
}

func isNil[T comparable](v T) bool {
	var zero T
	return v == zero
}

func (f ClientFinder) subscription(ctx context.Context, res Resolved, topicID string) (proto.Message, error) {
	if topicID == "" {
		return nil, nil // the topic is still to be created
	}
	subs, err := collect(f.PubSub.ListSubscriptions(ctx, res.ProjectID, topicID))
	if err != nil {
		return nil, err
	}
	found, err := findByName(subs, res.Metadata.Name, (*pubsubv1.Subscription).GetName)
	if err != nil || found == nil {
		return nil, err
	}
	return found, nil
}

func (f ClientFinder) bucket(ctx context.Context, projectID, name string) (proto.Message, error) {
	b, err := f.Storage.GetBucket(ctx, projectID, name)
	if status.Code(err) == codes.NotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return b, nil
}

func (f ClientFinder) customDomain(ctx context.Context, projectID, hostname string) (proto.Message, error) {
	ds, err := collect(f.Routing.ListCustomDomains(ctx, projectID, routing.DomainFilter{Hostname: hostname}))
	if err != nil || len(ds) == 0 {
		return nil, err
	}
	return ds[0], nil
}

// secret also asks for deleted Secrets, which keep their name until purged.
func (f ClientFinder) secret(ctx context.Context, projectID, name string) (proto.Message, error) {
	items, err := collect(f.Secret.ListSecrets(ctx, &secretv1.ListSecretsRequest{ProjectId: projectID, Name: name, ShowDeleted: true}))
	if err != nil {
		return nil, err
	}
	found, err := findSecret(items, name)
	if err != nil || found == nil {
		return nil, err
	}
	return found, nil
}

// findSecret is findByName for Secrets: a deleted one is an error, because it
// can be neither updated nor created again under the same name.
func findSecret(items []*secretv1.Secret, name string) (*secretv1.Secret, error) {
	found, err := findByName(items, name, (*secretv1.Secret).GetName)
	if err != nil || found == nil || found.GetDeleteTime() == nil {
		return found, err
	}
	return nil, fmt.Errorf("the Secret is deleted and keeps its name until %s: restore it with `minerva secrets restore %s`, or declare another name",
		found.GetPurgeTime().AsTime().Format(time.RFC3339), name)
}

// findByName returns the one item called name, nil when absent. Two items
// sharing a name is an error: apply must not guess which one is meant.
func findByName[I comparable](items []I, name string, nameOfItem func(I) string) (I, error) {
	var found I
	for _, it := range items {
		if nameOfItem(it) != name {
			continue
		}
		if !isNil(found) {
			return found, fmt.Errorf("more than one resource is named %q", name)
		}
		found = it
	}
	return found, nil
}

var _ Lister = ClientFinder{}

// List returns every live resource of kind in the scope, for apply --prune.
func (f ClientFinder) List(ctx context.Context, kind Kind, projectID, environmentID string) ([]proto.Message, error) {
	switch kind {
	case KindEnvironment:
		return asMessages(collect(f.Project.ListEnvironments(ctx, projectID)))
	case KindApplication:
		return asMessages(collect(f.Application.ListApplications(ctx, projectID, environmentID)))
	case KindFunction:
		return asMessages(collect(f.Function.ListFunctions(ctx, projectID, environmentID)))
	case KindJob:
		return asMessages(collect(f.Application.ListJobs(ctx, projectID, environmentID)))
	case KindVolume:
		return asMessages(collect(f.Application.ListVolumes(ctx, projectID, environmentID)))
	case KindCustomDomain:
		return asMessages(collect(f.Routing.ListCustomDomains(ctx, projectID, routing.DomainFilter{EnvironmentID: environmentID})))
	case KindDatabase:
		return asMessages(collect(f.Database.ListDatabases(ctx, projectID, environmentID)))
	case KindKV:
		return asMessages(collect(f.KV.ListKVStores(ctx, projectID, environmentID)))
	case KindTopic:
		return asMessages(collect(f.PubSub.ListTopics(ctx, projectID)))
	case KindSubscription:
		return asMessages(collect(f.PubSub.ListSubscriptions(ctx, projectID, "")))
	case KindBucket:
		return asMessages(collect(f.Storage.ListBuckets(ctx, projectID)))
	case KindSecret:
		return asMessages(collect(f.Secret.ListSecrets(ctx, &secretv1.ListSecretsRequest{ProjectId: projectID})))
	}
	return nil, fmt.Errorf("cannot list %s", kind)
}

// ListWorkspaces implements Lister.
func (f ClientFinder) ListWorkspaces(ctx context.Context, projectID, environmentID string) ([]string, error) {
	if f.Workspace == nil {
		return nil, errors.New("the finder cannot list Workspaces")
	}
	workspaces, err := collect(f.Workspace.ListWorkspaces(ctx, projectID, environmentID))
	if err != nil {
		return nil, err
	}
	names := make([]string, len(workspaces))
	for i, w := range workspaces {
		names[i] = w.GetName()
	}
	return names, nil
}

func asMessages[T proto.Message](items []T, err error) ([]proto.Message, error) {
	if err != nil {
		return nil, err
	}
	out := make([]proto.Message, len(items))
	for i, it := range items {
		out[i] = it
	}
	return out, nil
}
