package manifest

import (
	"bytes"
	"context"
	"fmt"

	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/sdk/go/application"
	"github.com/lon9/minerva/sdk/go/config"
	"github.com/lon9/minerva/sdk/go/database"
	"github.com/lon9/minerva/sdk/go/function"
	"github.com/lon9/minerva/sdk/go/kv"
	"github.com/lon9/minerva/sdk/go/project"
	"github.com/lon9/minerva/sdk/go/pubsub"
	"github.com/lon9/minerva/sdk/go/routing"
	"github.com/lon9/minerva/sdk/go/secret"
	"github.com/lon9/minerva/sdk/go/storage"
)

// LiveReader lists the live resources an export reads. It embeds Lookup, so
// projects and environments are found the way apply finds them.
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

// ExportProject renders a Project's live resources as a multi-document
// manifest that `apply` reads back. environment, when set, limits the export to
// that Environment and what lives in it; the Project-level Secrets, Topics,
// Subscriptions and Buckets are then left out.
//
// A resource that cannot be written as a manifest (a custom domain whose
// Application is gone) is skipped and
// reported in warnings. A failure to read anything aborts the export, so a
// partial Project is never presented as complete.
func ExportProject(ctx context.Context, r LiveReader, projectRef, environment string) (doc []byte, warnings []string, err error) {
	rs := &resolver{lk: r, envs: map[string][]*projectv1.Environment{}}
	projectID, err := rs.project(ctx, projectRef)
	if err != nil {
		return nil, nil, err
	}
	envs, err := r.Environments(ctx, projectID)
	if err != nil {
		return nil, nil, fmt.Errorf("list environments: %w", err)
	}
	if envs, err = selectEnvironments(envs, environment); err != nil {
		return nil, nil, err
	}

	e := &exporter{ctx: ctx, r: r, projectID: projectID, projectName: manifestProjectRef(rs.projects, projectID)}
	for _, env := range envs {
		e.add(KindEnvironment, env, Metadata{Name: env.GetName()}, nil)
	}
	if environment == "" {
		if err := e.projectLevel(); err != nil {
			return nil, nil, err
		}
	}
	for _, env := range envs {
		if err := e.environment(env); err != nil {
			return nil, nil, err
		}
	}
	if err := e.customDomains(envs); err != nil {
		return nil, nil, err
	}
	if e.err != nil {
		return nil, nil, e.err
	}
	return bytes.Join(e.docs, []byte("---\n")), e.warnings, nil
}

func selectEnvironments(all []*projectv1.Environment, name string) ([]*projectv1.Environment, error) {
	if name == "" {
		return all, nil
	}
	for _, env := range all {
		if env.GetName() == name {
			return []*projectv1.Environment{env}, nil
		}
	}
	return nil, fmt.Errorf("environment %q not found in the project", name)
}

// manifestProjectRef is the project's name when no other project shares it,
// else its id: the form Resolve accepts without ambiguity.
func manifestProjectRef(projects []*projectv1.Project, id string) string {
	var name string
	shared := 0
	for _, p := range projects {
		if p.GetProjectId() == id {
			name = p.GetName()
		}
	}
	for _, p := range projects {
		if p.GetName() == name {
			shared++
		}
	}
	if name == "" || shared != 1 {
		return id
	}
	return name
}

type exporter struct {
	ctx         context.Context
	r           LiveReader
	projectID   string
	projectName string
	docs        [][]byte
	warnings    []string
	err         error
}

// add exports one resource; the first failure is kept and later adds are no-ops.
func (e *exporter) add(kind Kind, live proto.Message, meta Metadata, refs map[string]string) {
	if e.err != nil {
		return
	}
	meta.Project = e.projectName
	doc, err := ExportResource(kind, live, meta, refs)
	if err != nil {
		e.err = err
		return
	}
	e.docs = append(e.docs, doc)
}

// addMounting exports an Application or Job with its volumes named, not
// numbered, so the manifest applies in any Environment. One that mounts a Volume
// that is gone is skipped, like a Config whose store is gone.
func (e *exporter) addMounting(kind Kind, live proto.Message, meta Metadata, names storeNames) {
	named, unknown := names.mounted(live)
	if len(unknown) > 0 {
		e.warn(kind, meta.Name, fmt.Sprintf("mounts Volumes that do not exist any more: %v", unknown))
		return
	}
	e.add(kind, named, meta, nil)
}

// warn records a resource that is left out, rather than failing the export.
func (e *exporter) warn(kind Kind, name, why string) {
	e.warnings = append(e.warnings, fmt.Sprintf("skipped %s %q: %s", kind, name, why))
}

func (e *exporter) projectLevel() error {
	secrets, err := e.r.Secrets(e.ctx, e.projectID)
	if err != nil && !IsServiceNotEnabled(err) {
		return fmt.Errorf("list secrets: %w", err)
	}
	for _, s := range secrets {
		e.add(KindSecret, s, Metadata{Name: s.GetName()}, nil)
	}
	topics, err := e.r.Topics(e.ctx, e.projectID)
	if err != nil {
		return fmt.Errorf("list topics: %w", err)
	}
	for _, t := range topics {
		e.add(KindTopic, t, Metadata{Name: t.GetName()}, nil)
	}
	for _, t := range topics {
		subs, err := e.r.Subscriptions(e.ctx, e.projectID, t.GetTopicId())
		if err != nil {
			return fmt.Errorf("list subscriptions of topic %q: %w", t.GetName(), err)
		}
		for _, s := range subs {
			e.add(KindSubscription, s, Metadata{Name: s.GetName()}, map[string]string{"topic": t.GetName()})
		}
	}
	buckets, err := e.r.Buckets(e.ctx, e.projectID)
	if err != nil {
		return fmt.Errorf("list buckets: %w", err)
	}
	for _, b := range buckets {
		e.add(KindBucket, b, Metadata{Name: b.GetName()}, nil)
	}
	return nil
}

func (e *exporter) environment(env *projectv1.Environment) error {
	p, id, scope := e.projectID, env.GetEnvironmentId(), Metadata{Environment: env.GetName()}
	named := func(name string) Metadata { m := scope; m.Name = name; return m }

	revs, err := e.r.ConfigRevisions(e.ctx, p, id)
	if err != nil {
		return fmt.Errorf("list configs of environment %q: %w", env.GetName(), err)
	}
	dbs, err := e.r.Databases(e.ctx, p, id)
	if err != nil {
		return fmt.Errorf("list databases of environment %q: %w", env.GetName(), err)
	}
	kvs, err := e.r.KVStores(e.ctx, p, id)
	if err != nil && !IsServiceNotEnabled(err) {
		return fmt.Errorf("list kvstores of environment %q: %w", env.GetName(), err)
	}
	// A Config refers to its stores by name, so they are listed before it is exported.
	names := storeNames{kv: map[string]string{}, database: map[string]string{}, volume: map[string]string{}}
	for _, d := range dbs {
		e.add(KindDatabase, d, named(d.GetName()), nil)
		names.database[d.GetDatabaseId()] = d.GetName()
	}
	for _, k := range kvs {
		e.add(KindKV, k, named(k.GetName()), nil)
		names.kv[k.GetKvStoreId()] = k.GetName()
	}
	vols, err := e.r.Volumes(e.ctx, p, id)
	if err != nil {
		return fmt.Errorf("list volumes of environment %q: %w", env.GetName(), err)
	}
	for _, v := range vols {
		e.add(KindVolume, v, named(v.GetName()), nil)
		names.volume[v.GetVolumeId()] = v.GetName()
	}
	e.configs(revs, named, names)
	apps, err := e.r.Applications(e.ctx, p, id)
	if err != nil {
		return fmt.Errorf("list applications of environment %q: %w", env.GetName(), err)
	}
	for _, a := range apps {
		e.addMounting(KindApplication, a, named(a.GetName()), names)
	}
	fns, err := e.r.Functions(e.ctx, p, id)
	if err != nil {
		return fmt.Errorf("list functions of environment %q: %w", env.GetName(), err)
	}
	for _, f := range fns {
		e.add(KindFunction, f, named(f.GetName()), nil)
	}
	jobs, err := e.r.Jobs(e.ctx, p, id)
	if err != nil {
		return fmt.Errorf("list jobs of environment %q: %w", env.GetName(), err)
	}
	for _, j := range jobs {
		e.addMounting(KindJob, j, named(j.GetName()), names)
	}
	return nil
}

// configs exports the latest revision of each config, under the config's name.
func (e *exporter) configs(revs []*configv1.ConfigRevision, named func(string) Metadata, names storeNames) {
	seen := map[string]bool{}
	for _, rev := range revs {
		name := rev.GetConfigName()
		if seen[name] {
			continue
		}
		seen[name] = true
		meta := named(name)
		meta.Project = e.projectName
		latest, unknown := names.named(LatestConfigRevision(revs, name))
		if len(unknown) > 0 {
			e.warn(KindConfig, name, fmt.Sprintf("refers to KVStores or Databases that do not exist any more: %v", unknown))
			continue
		}
		doc, err := ExportResource(KindConfig, latest, meta, nil)
		if err != nil {
			e.warn(KindConfig, name, err.Error())
			continue
		}
		e.docs = append(e.docs, doc)
	}
}

// customDomains names each domain's target by Application or Function name,
// which needs the names of the Environment the domain belongs to.
func (e *exporter) customDomains(envs []*projectv1.Environment) error {
	domains, err := e.r.CustomDomains(e.ctx, e.projectID)
	if err != nil {
		return fmt.Errorf("list custom domains: %w", err)
	}
	byID := map[string]*projectv1.Environment{}
	for _, env := range envs {
		byID[env.GetEnvironmentId()] = env
	}
	for _, d := range domains {
		env, ok := byID[d.GetEnvironmentId()]
		if !ok {
			continue // outside the exported Environment(s)
		}
		ref, err := e.domainTarget(env, d)
		if err != nil {
			return err
		}
		if ref == nil {
			e.warn(KindCustomDomain, d.GetHostname(), "its Application or Function no longer exists")
			continue
		}
		e.add(KindCustomDomain, d, Metadata{Name: d.GetHostname(), Environment: env.GetName()}, ref)
	}
	return e.err
}

func (e *exporter) domainTarget(env *projectv1.Environment, d *routingv1.CustomDomain) (map[string]string, error) {
	p, id := e.projectID, env.GetEnvironmentId()
	if appID := d.GetApplicationId(); appID != "" {
		apps, err := e.r.Applications(e.ctx, p, id)
		if err != nil {
			return nil, fmt.Errorf("list applications of environment %q: %w", env.GetName(), err)
		}
		for _, a := range apps {
			if a.GetApplicationId() == appID {
				return map[string]string{"application": a.GetName()}, nil
			}
		}
		return nil, nil
	}
	fns, err := e.r.Functions(e.ctx, p, id)
	if err != nil {
		return nil, fmt.Errorf("list functions of environment %q: %w", env.GetName(), err)
	}
	for _, f := range fns {
		if f.GetFunctionId() == d.GetFunctionId() {
			return map[string]string{"function": f.GetName()}, nil
		}
	}
	return nil, nil
}

// ClientReader is the LiveReader backed by the SDK clients.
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

func (c ClientReader) Projects(ctx context.Context) ([]*projectv1.Project, error) {
	return collect(c.Project.ListProjects(ctx))
}

func (c ClientReader) Environments(ctx context.Context, projectID string) ([]*projectv1.Environment, error) {
	return collect(c.Project.ListEnvironments(ctx, projectID))
}

func (c ClientReader) Applications(ctx context.Context, p, e string) ([]*applicationv1.Application, error) {
	return collect(c.Application.ListApplications(ctx, p, e))
}

func (c ClientReader) Functions(ctx context.Context, p, e string) ([]*functionv1.Function, error) {
	return collect(c.Function.ListFunctions(ctx, p, e))
}

func (c ClientReader) Volumes(ctx context.Context, p, e string) ([]*applicationv1.Volume, error) {
	return collect(c.Application.ListVolumes(ctx, p, e))
}

func (c ClientReader) Jobs(ctx context.Context, p, e string) ([]*applicationv1.Job, error) {
	return collect(c.Application.ListJobs(ctx, p, e))
}

func (c ClientReader) Databases(ctx context.Context, p, e string) ([]*databasev1.Database, error) {
	return collect(c.Database.ListDatabases(ctx, p, e))
}

func (c ClientReader) KVStores(ctx context.Context, p, e string) ([]*kvv1.KVStore, error) {
	return collect(c.KV.ListKVStores(ctx, p, e))
}

func (c ClientReader) ConfigRevisions(ctx context.Context, p, e string) ([]*configv1.ConfigRevision, error) {
	return collect(c.Config.ListConfigRevisions(ctx, p, e, ""))
}

func (c ClientReader) Topics(ctx context.Context, p string) ([]*pubsubv1.Topic, error) {
	return collect(c.PubSub.ListTopics(ctx, p))
}

func (c ClientReader) Subscriptions(ctx context.Context, p, topicID string) ([]*pubsubv1.Subscription, error) {
	return collect(c.PubSub.ListSubscriptions(ctx, p, topicID))
}

func (c ClientReader) Buckets(ctx context.Context, p string) ([]*storagev1.Bucket, error) {
	return collect(c.Storage.ListBuckets(ctx, p))
}

func (c ClientReader) CustomDomains(ctx context.Context, p string) ([]*routingv1.CustomDomain, error) {
	return collect(c.Routing.ListCustomDomains(ctx, p, routing.DomainFilter{}))
}

func (c ClientReader) Secrets(ctx context.Context, p string) ([]*secretv1.Secret, error) {
	return collect(c.Secret.ListSecrets(ctx, &secretv1.ListSecretsRequest{ProjectId: p}))
}
