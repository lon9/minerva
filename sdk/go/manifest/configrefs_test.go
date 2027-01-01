package manifest

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
)

// A Config names its KVStore and Database in kvStoreId / databaseId; apply turns the
// names into ids, so one manifest works in every Environment.
const configRefsManifest = `
apiVersion: minerva.dev/v1
kind: Config
metadata: {name: app, project: shop, environment: prod}
spec:
  kvRefs:
    - {name: KV_URI, kvStoreId: cache, key: uri}
  databaseRefs:
    - {name: DB_URI, databaseId: orders, key: uri}
---
apiVersion: minerva.dev/v1
kind: Database
metadata: {name: orders, project: shop, environment: prod}
---
apiVersion: minerva.dev/v1
kind: KVStore
metadata: {name: cache, project: shop, environment: prod}
`

func configRefsResolved(t *testing.T) []Resolved {
	t.Helper()
	ordered, err := Order(mustParseInternal(t, configRefsManifest))
	require.NoError(t, err)
	out := make([]Resolved, len(ordered))
	for i, r := range ordered {
		out[i] = Resolved{Resource: r, ProjectID: "p1", EnvironmentID: "e1"}
	}
	return out
}

func mustParseInternal(t *testing.T, src string) []Resource {
	t.Helper()
	rs, err := Parse(strings.NewReader(src))
	require.NoError(t, err)
	return rs
}

func configEntry(t *testing.T, p Plan) Entry {
	t.Helper()
	for _, e := range p.Entries {
		if e.Resolved.Kind == KindConfig {
			return e
		}
	}
	t.Fatal("no Config in the plan")
	return Entry{}
}

func TestOrder_PutsTheKVStoreAndDatabaseBeforeTheConfigThatNamesThem(t *testing.T) {
	// Act
	ordered, err := Order(mustParseInternal(t, configRefsManifest))

	// Assert
	require.NoError(t, err)
	var names []string
	for _, r := range ordered {
		names = append(names, string(r.Kind))
	}
	assert.Equal(t, "Config", names[len(names)-1], "the Config comes last: %v", names)
}

func TestBuildPlan_ConfigRefsNamesBecomeIdsOfExistingStores(t *testing.T) {
	// Arrange
	f := &fakeFinder{live: map[string]proto.Message{
		"KVStore/cache":   &kvv1.KVStore{KvStoreId: "kv-1", Name: "cache"},
		"Database/orders": &databasev1.Database{DatabaseId: "db-1", Name: "orders"},
		"Config/app": &configv1.ConfigRevision{Name: "app-1", ConfigName: "app", Revision: 1,
			KvRefs:       []*configv1.KVRef{{Name: "KV_URI", KvStoreId: "kv-1", Key: "uri"}},
			DatabaseRefs: []*configv1.DatabaseRef{{Name: "DB_URI", DatabaseId: "db-1", Key: "uri"}}},
	}}

	// Act
	plan, err := BuildPlan(context.Background(), f, configRefsResolved(t), Marking{})

	// Assert
	require.NoError(t, err)
	e := configEntry(t, plan)
	cfg := e.Resolved.Spec.(*configv1.CreateConfigRevisionRequest)
	assert.Equal(t, "kv-1", cfg.KvRefs[0].KvStoreId)
	assert.Equal(t, "db-1", cfg.DatabaseRefs[0].DatabaseId)
	assert.Equal(t, ActionNone, e.Change.Action, "the live revision already holds those ids")
}

func TestBuildPlan_ConfigRefsToStoresStillToBeCreatedAreNotAnError(t *testing.T) {
	// Arrange: nothing exists yet
	f := &fakeFinder{}

	// Act
	plan, err := BuildPlan(context.Background(), f, configRefsResolved(t), Marking{})

	// Assert
	require.NoError(t, err)
	assert.Equal(t, ActionCreate, configEntry(t, plan).Change.Action)
}

func TestBuildPlan_ConfigRefToAnUnknownStoreNamesItAndExplainsNamesAreRequired(t *testing.T) {
	// Arrange: the KVStore is neither declared nor existing
	src := strings.Join(strings.Split(configRefsManifest, "---")[:2], "---")
	ordered, err := Order(mustParseInternal(t, src))
	require.NoError(t, err)
	var rs []Resolved
	for _, r := range ordered {
		rs = append(rs, Resolved{Resource: r, ProjectID: "p1", EnvironmentID: "e1"})
	}

	// Act
	_, err = BuildPlan(context.Background(), &fakeFinder{}, rs, Marking{})

	// Assert
	require.Error(t, err)
	assert.Contains(t, err.Error(), `KVStore "cache"`)
	assert.Contains(t, err.Error(), "name")
}

func TestApply_CreatesTheStoresThenTheConfigWithTheirNewIds(t *testing.T) {
	// Arrange
	c := newCluster(nil)

	// Act
	_, err := Apply(context.Background(), c, c, configRefsResolved(t), fastOpts)

	// Assert
	require.NoError(t, err)
	last := c.requests[len(c.requests)-1].(*configv1.CreateConfigRevisionRequest)
	assert.Equal(t, "kv-new", last.KvRefs[0].KvStoreId)
	assert.Equal(t, "db-new", last.DatabaseRefs[0].DatabaseId)
	assert.Len(t, c.requests, 3)
}

func TestExportProject_ConfigRefsUseNamesAndApplyBack(t *testing.T) {
	// Arrange
	r := shopReader()
	r.dbs = map[string][]*databasev1.Database{"e1": {{DatabaseId: "db-1", Name: "orders"}}}
	r.kvs["e1"][0].KvStoreId = "kv-1"
	r.configs["e1"] = append(r.configs["e1"], &configv1.ConfigRevision{Name: "web-1", ConfigName: "web", Revision: 1,
		KvRefs:       []*configv1.KVRef{{Name: "KV_URI", KvStoreId: "kv-1", Key: "uri"}},
		DatabaseRefs: []*configv1.DatabaseRef{{Name: "DB_URI", DatabaseId: "db-1", Key: "uri"}}})

	// Act
	doc, warnings, err := ExportProject(context.Background(), r, "shop", "prod")

	// Assert
	require.NoError(t, err)
	assert.Empty(t, warnings)
	assert.False(t, bytes.Contains(doc, []byte("kv-1")) || bytes.Contains(doc, []byte("db-1")), "ids leaked into the export:\n%s", doc)
	var cfg *configv1.CreateConfigRevisionRequest
	for _, res := range parseAll(t, doc) {
		if res.Kind == KindConfig && res.Metadata.Name == "web" {
			cfg = res.Spec.(*configv1.CreateConfigRevisionRequest)
		}
	}
	require.NotNil(t, cfg)
	assert.Equal(t, "cache", cfg.KvRefs[0].KvStoreId)
	assert.Equal(t, "orders", cfg.DatabaseRefs[0].DatabaseId)
}

func TestRefProbe_KeepsTheEnvironmentWhenItCameFromTheFlagNotTheMetadata(t *testing.T) {
	// Arrange: --environment names the Environment, so metadata.environment is empty
	// while the resolver has filled in the id.
	cfg := Resolved{
		Resource:  Resource{Kind: KindConfig, Metadata: Metadata{Name: "app", Project: "shop"}},
		ProjectID: "p1", EnvironmentID: "e1",
	}

	// Act
	probe := refProbe(cfg, KindKV, "cache")

	// Assert
	assert.Equal(t, "e1", probe.EnvironmentID, "a KVStore is looked up in the Environment of its Config")
	assert.False(t, probe.EnvironmentPending)
}

func TestRefProbe_KeepsAPendingEnvironmentWhenItCameFromTheFlag(t *testing.T) {
	// Arrange
	cfg := Resolved{
		Resource:  Resource{Kind: KindConfig, Metadata: Metadata{Name: "app", Project: "shop"}},
		ProjectID: "p1", EnvironmentPending: true,
	}

	// Act
	probe := refProbe(cfg, KindKV, "cache")

	// Assert
	assert.True(t, probe.EnvironmentPending)
}

func TestRefProbe_LeavesAProjectScopedTargetWithoutAnEnvironment(t *testing.T) {
	// Arrange
	sub := Resolved{
		Resource:  Resource{Kind: KindSubscription, Metadata: Metadata{Name: "s", Project: "shop"}},
		ProjectID: "p1", EnvironmentID: "e1",
	}

	// Act
	probe := refProbe(sub, KindTopic, "orders")

	// Assert
	assert.Empty(t, probe.EnvironmentID)
	assert.False(t, probe.EnvironmentPending)
}
