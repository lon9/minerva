package manifest

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
)

type fakeReader struct {
	apps      map[string][]*applicationv1.Application // by environment id
	fns       map[string][]*functionv1.Function
	configs   map[string][]*configv1.ConfigRevision
	topics    []*pubsubv1.Topic
	subs      map[string][]*pubsubv1.Subscription // by topic id
	buckets   []*storagev1.Bucket
	kvs       map[string][]*kvv1.KVStore // by environment id
	domains   []*routingv1.CustomDomain
	environs  []*projectv1.Environment
	projects  []*projectv1.Project
	failKinds map[Kind]error
	secrets   []*secretv1.Secret
	dbs       map[string][]*databasev1.Database // by environment id
	vols      map[string][]*applicationv1.Volume
	jobs      map[string][]*applicationv1.Job
}

func (f fakeReader) Projects(context.Context) ([]*projectv1.Project, error) { return f.projects, nil }
func (f fakeReader) Environments(context.Context, string) ([]*projectv1.Environment, error) {
	return f.environs, nil
}
func (f fakeReader) Applications(_ context.Context, _, e string) ([]*applicationv1.Application, error) {
	return f.apps[e], f.failKinds[KindApplication]
}
func (f fakeReader) Functions(_ context.Context, _, e string) ([]*functionv1.Function, error) {
	return f.fns[e], nil
}
func (f fakeReader) Jobs(_ context.Context, _, e string) ([]*applicationv1.Job, error) {
	return f.jobs[e], nil
}
func (f fakeReader) Volumes(_ context.Context, _, e string) ([]*applicationv1.Volume, error) {
	return f.vols[e], nil
}
func (f fakeReader) Databases(_ context.Context, _, e string) ([]*databasev1.Database, error) {
	return f.dbs[e], nil
}
func (f fakeReader) KVStores(_ context.Context, _, e string) ([]*kvv1.KVStore, error) {
	return f.kvs[e], f.failKinds[KindKV]
}
func (f fakeReader) ConfigRevisions(_ context.Context, _, e string) ([]*configv1.ConfigRevision, error) {
	return f.configs[e], nil
}
func (f fakeReader) Topics(context.Context, string) ([]*pubsubv1.Topic, error) { return f.topics, nil }
func (f fakeReader) Subscriptions(_ context.Context, _, topicID string) ([]*pubsubv1.Subscription, error) {
	return f.subs[topicID], nil
}
func (f fakeReader) Secrets(context.Context, string) ([]*secretv1.Secret, error) {
	return f.secrets, nil
}
func (f fakeReader) Buckets(context.Context, string) ([]*storagev1.Bucket, error) {
	return f.buckets, nil
}
func (f fakeReader) CustomDomains(context.Context, string) ([]*routingv1.CustomDomain, error) {
	return f.domains, nil
}

func shopReader() fakeReader {
	return fakeReader{
		projects: []*projectv1.Project{{ProjectId: "p1", Name: "shop"}},
		environs: []*projectv1.Environment{
			{EnvironmentId: "e1", ProjectId: "p1", Name: "prod"},
			{EnvironmentId: "e2", ProjectId: "p1", Name: "staging"},
		},
		apps: map[string][]*applicationv1.Application{
			"e1": {{ApplicationId: "a1", Name: "web", DisplayName: "Web"}},
			"e2": {{ApplicationId: "a2", Name: "web-stg"}},
		},
		configs: map[string][]*configv1.ConfigRevision{
			"e1": {
				{Name: "app-1", ConfigName: "app", Revision: 1, Data: map[string]string{"A": "old"}},
				{Name: "app-2", ConfigName: "app", Revision: 2, Data: map[string]string{"A": "new"}},
			},
		},
		vols:    map[string][]*applicationv1.Volume{"e1": {{VolumeId: "v1", Name: "data", DisplayName: "Data", SizeGb: 5, DeletionProtection: true}}},
		kvs:     map[string][]*kvv1.KVStore{"e1": {{KvStoreId: "k1", Name: "cache", DisplayName: "Cache", Plan: kvv1.KVPlan_KV_PLAN_NANO}}},
		topics:  []*pubsubv1.Topic{{TopicId: "t1", Name: "orders"}},
		subs:    map[string][]*pubsubv1.Subscription{"t1": {{SubscriptionId: "s1", TopicId: "t1", Name: "billing", MaxDeliver: 5}}},
		buckets: []*storagev1.Bucket{{Name: "assets"}},
		secrets: []*secretv1.Secret{{SecretId: "sec-1", Name: "api-token"}},
		domains: []*routingv1.CustomDomain{{CustomDomainId: "d1", EnvironmentId: "e1", Hostname: "www.example.test",
			Target: &routingv1.CustomDomain_ApplicationId{ApplicationId: "a1"}}},
	}
}

func parseAll(t *testing.T, doc []byte) []Resource {
	t.Helper()
	rs, err := Parse(bytes.NewReader(doc))
	require.NoError(t, err, string(doc))
	_, err = Order(rs)
	require.NoError(t, err, "exported documents must be orderable")
	return rs
}

func kindsOf(rs []Resource) map[Kind][]string {
	out := map[Kind][]string{}
	for _, r := range rs {
		out[r.Kind] = append(out[r.Kind], r.Metadata.Name)
	}
	return out
}

func TestExportProject_ExportsEveryKindAndAppliesBack(t *testing.T) {
	// Arrange
	r := shopReader()

	// Act
	doc, warnings, err := ExportProject(context.Background(), r, "shop", "")

	// Assert
	require.NoError(t, err)
	assert.Empty(t, warnings)
	got := kindsOf(parseAll(t, doc))
	assert.ElementsMatch(t, []string{"prod", "staging"}, got[KindEnvironment])
	assert.ElementsMatch(t, []string{"web", "web-stg"}, got[KindApplication])
	assert.Equal(t, []string{"cache"}, got[KindKV])
	assert.Equal(t, []string{"data"}, got[KindVolume])
	assert.Equal(t, []string{"orders"}, got[KindTopic])
	assert.Equal(t, []string{"billing"}, got[KindSubscription])
	assert.Equal(t, []string{"assets"}, got[KindBucket])
	assert.Equal(t, []string{"api-token"}, got[KindSecret])
	assert.Equal(t, []string{"www.example.test"}, got[KindCustomDomain])
}

func TestExportProject_ConfigExportsOnlyTheLatestRevisionUnderItsConfigName(t *testing.T) {
	r := shopReader()

	doc, _, err := ExportProject(context.Background(), r, "shop", "")

	require.NoError(t, err)
	var cfgs []Resource
	for _, res := range parseAll(t, doc) {
		if res.Kind == KindConfig {
			cfgs = append(cfgs, res)
		}
	}
	require.Len(t, cfgs, 1)
	assert.Equal(t, "app", cfgs[0].Metadata.Name)
	assert.Equal(t, map[string]string{"A": "new"}, cfgs[0].Spec.(*configv1.CreateConfigRevisionRequest).Data)
}

func TestExportProject_ReferencesUseNamesNotIds(t *testing.T) {
	r := shopReader()

	doc, _, err := ExportProject(context.Background(), r, "shop", "")

	require.NoError(t, err)
	for _, res := range parseAll(t, doc) {
		switch res.Kind {
		case KindSubscription:
			assert.Equal(t, map[string]string{"topic": "orders"}, res.Refs)
		case KindCustomDomain:
			assert.Equal(t, map[string]string{"application": "web"}, res.Refs)
			assert.Equal(t, "prod", res.Metadata.Environment)
		}
	}
	assert.NotContains(t, string(doc), "t1")
	assert.NotContains(t, string(doc), "a1")
}

func TestExportProject_EnvironmentFilterKeepsOnlyThatEnvironment(t *testing.T) {
	r := shopReader()

	doc, _, err := ExportProject(context.Background(), r, "shop", "staging")

	require.NoError(t, err)
	got := kindsOf(parseAll(t, doc))
	assert.Equal(t, map[Kind][]string{KindEnvironment: {"staging"}, KindApplication: {"web-stg"}}, got)
}

func TestExportProject_UnknownEnvironmentIsAnError(t *testing.T) {
	r := shopReader()

	_, _, err := ExportProject(context.Background(), r, "shop", "nope")

	require.ErrorContains(t, err, "nope")
}

func TestExportProject_UnknownProjectIsAnError(t *testing.T) {
	r := shopReader()

	_, _, err := ExportProject(context.Background(), r, "ghost", "")

	require.ErrorContains(t, err, "ghost")
}

func TestExportProject_SkipsWhatCannotBeExportedAndSaysWhy(t *testing.T) {
	r := shopReader()
	r.domains = append(r.domains, &routingv1.CustomDomain{EnvironmentId: "e1", Hostname: "gone.example.test",
		Target: &routingv1.CustomDomain_ApplicationId{ApplicationId: "missing"}})

	doc, warnings, err := ExportProject(context.Background(), r, "shop", "")

	require.NoError(t, err)
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "gone.example.test")
	got := kindsOf(parseAll(t, doc))
	assert.Equal(t, []string{"app"}, got[KindConfig])
	assert.Equal(t, []string{"www.example.test"}, got[KindCustomDomain])
}

func TestExportProject_ReadFailureAbortsInsteadOfExportingAPartialProject(t *testing.T) {
	r := shopReader()
	r.failKinds = map[Kind]error{KindApplication: assert.AnError}

	_, _, err := ExportProject(context.Background(), r, "shop", "")

	require.ErrorIs(t, err, assert.AnError)
}

func TestExportProject_CustomDomainOfAFunctionRefsTheFunctionByName(t *testing.T) {
	r := shopReader()
	r.fns = map[string][]*functionv1.Function{"e1": {{FunctionId: "f1", Name: "hook"}}}
	r.domains = []*routingv1.CustomDomain{{EnvironmentId: "e1", Hostname: "hook.example.test",
		Target: &routingv1.CustomDomain_FunctionId{FunctionId: "f1"}}}

	doc, warnings, err := ExportProject(context.Background(), r, "shop", "")

	require.NoError(t, err)
	assert.Empty(t, warnings)
	for _, res := range parseAll(t, doc) {
		if res.Kind == KindCustomDomain {
			assert.Equal(t, map[string]string{"function": "hook"}, res.Refs)
		}
	}
}
