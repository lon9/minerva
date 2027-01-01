package manifest

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

// roundTrip exports live, parses the document back and compares it with live:
// a faithful export declares exactly what is already running.
func roundTrip(t *testing.T, kind Kind, live proto.Message, meta Metadata, refs map[string]string) Resource {
	t.Helper()
	doc, err := ExportResource(kind, live, meta, refs)
	require.NoError(t, err)

	got, err := Parse(bytes.NewReader(doc))
	require.NoError(t, err, "exported document must parse:\n%s", doc)
	require.Len(t, got, 1)
	assert.Equal(t, kind, got[0].Kind)

	change, err := CompareDeclared(got[0].Spec, live, got[0].Declared)
	require.NoError(t, err)
	assert.Equal(t, ActionNone, change.Action, "paths=%v immutable=%v\n%s", change.Paths, change.Immutable, doc)
	return got[0]
}

func TestExportResource_ApplicationRoundTripsAndDropsOutputFields(t *testing.T) {
	// Arrange
	live := &applicationv1.Application{
		ApplicationId:     "app-id",
		ProjectId:         "p-id",
		EnvironmentId:     "e-id",
		Name:              "web",
		DisplayName:       "Web",
		Kind:              applicationv1.ApplicationKind_APPLICATION_KIND_WORKER,
		Scaling:           &applicationv1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 3},
		ActiveReleaseRef:  "rel-1",
		CurrentReleaseRef: "rel-1",
		ReadyReplicas:     2,
		Hostname:          "web.example.test",
		Etag:              "etag-1",
	}
	meta := Metadata{Name: "web", Project: "shop", Environment: "prod"}

	// Act
	doc, err := ExportResource(KindApplication, live, meta, nil)
	require.NoError(t, err)
	got := roundTrip(t, KindApplication, live, meta, nil)

	// Assert
	text := string(doc)
	assert.Contains(t, text, "kind: Application")
	assert.Contains(t, text, "name: web")
	assert.Contains(t, text, "project: shop")
	assert.Contains(t, text, "environment: prod")
	for _, outputOnly := range []string{"app-id", "e-id", "rel-1", "etag-1", "web.example.test", "readyReplicas"} {
		assert.NotContains(t, text, outputOnly)
	}
	assert.Equal(t, "web", got.Metadata.Name)
}

func TestExportResource_ProjectScopedKindOmitsEnvironment(t *testing.T) {
	live := &pubsubv1.Topic{TopicId: "t-id", ProjectId: "p-id", Name: "orders", RetentionSeconds: 3600}

	doc, err := ExportResource(KindTopic, live, Metadata{Name: "orders", Project: "shop", Environment: "ignored"}, nil)
	require.NoError(t, err)

	assert.NotContains(t, string(doc), "environment")
	roundTrip(t, KindTopic, live, Metadata{Name: "orders", Project: "shop"}, nil)
}

func TestExportResource_SubscriptionWritesTopicAsRefNotId(t *testing.T) {
	live := &pubsubv1.Subscription{SubscriptionId: "s-id", TopicId: "t-id", Name: "billing", AckWaitSeconds: 30, MaxDeliver: 5}
	meta := Metadata{Name: "billing", Project: "shop"}

	doc, err := ExportResource(KindSubscription, live, meta, map[string]string{"topic": "orders"})
	require.NoError(t, err)
	assert.NotContains(t, string(doc), "t-id")
	assert.Contains(t, string(doc), "topic: orders")

	got := roundTrip(t, KindSubscription, live, meta, map[string]string{"topic": "orders"})
	assert.Equal(t, map[string]string{"topic": "orders"}, got.Refs)
}

func TestExportResource_EnvironmentTakesNameFromMetadata(t *testing.T) {
	live := &projectv1.Environment{EnvironmentId: "e-id", ProjectId: "p-id", Name: "prod", ClusterId: "c1", Etag: "x"}

	roundTrip(t, KindEnvironment, live, Metadata{Name: "prod", Project: "shop"}, nil)
}

func TestExportResource_RejectsWrongLiveType(t *testing.T) {
	_, err := ExportResource(KindApplication, &pubsubv1.Topic{Name: "x"}, Metadata{Name: "x"}, nil)

	require.Error(t, err)
}

func TestExportResource_RejectsUnknownKind(t *testing.T) {
	_, err := ExportResource(Kind("Nope"), &pubsubv1.Topic{}, Metadata{Name: "x"}, nil)

	require.Error(t, err)
}

func TestExportResource_ConfigKeepsItsSecretReferences(t *testing.T) {
	live := &configv1.ConfigRevision{
		Name: "app-3", ConfigName: "app", Revision: 3, ProjectId: "p", EnvironmentId: "e",
		Data:       map[string]string{"LOG_LEVEL": "info"},
		SecretRefs: []*configv1.SecretRef{{Name: "API_KEY", Secret: "api-key", Version: 7}},
	}

	doc, err := ExportResource(KindConfig, live, Metadata{Name: "app", Project: "shop", Environment: "prod"}, nil)
	require.NoError(t, err)

	got, err := Parse(bytes.NewReader(doc))
	require.NoError(t, err, string(doc))
	refs := got[0].Spec.(*configv1.CreateConfigRevisionRequest).SecretRefs
	require.Len(t, refs, 1)
	assert.Equal(t, "api-key", refs[0].Secret)
	assert.Equal(t, int32(7), refs[0].Version)
	assert.NotContains(t, string(doc), "app-3", "the revision name is an output, not the config name")
}

func TestExportResource_OtherKindsRoundTrip(t *testing.T) {
	meta := Metadata{Project: "shop", Environment: "prod"}
	tests := []struct {
		kind Kind
		live proto.Message
		name string
	}{
		{KindBucket, &storagev1.Bucket{Name: "assets", ProjectId: "p"}, "assets"},
		{KindFunction, &functionv1.Function{Name: "hook", Settings: &functionv1.FunctionSettings{DisplayName: "Hook", Concurrency: 5}}, "hook"},
		{KindJob, &applicationv1.Job{Name: "nightly", Settings: &applicationv1.JobSettings{DisplayName: "Nightly", Schedule: "0 3 * * *"}}, "nightly"},
		{KindDatabase, &databasev1.Database{Name: "main", DisplayName: "Main"}, "main"},
		{KindKV, &kvv1.KVStore{Name: "cache", DisplayName: "Cache", Plan: kvv1.KVPlan_KV_PLAN_SMALL, EvictionPolicy: kvv1.KVEvictionPolicy_KV_EVICTION_POLICY_ALLKEYS_LRU}, "cache"},
		{KindVolume, &applicationv1.Volume{Name: "data", DisplayName: "Data", SizeGb: 5, DeletionProtection: true}, "data"},
	}
	for _, tt := range tests {
		t.Run(string(tt.kind), func(t *testing.T) {
			m := meta
			m.Name = tt.name

			roundTrip(t, tt.kind, tt.live, m, nil)
		})
	}
}

func TestExportResource_CustomDomainNeedsExactlyOneTarget(t *testing.T) {
	live := &routingv1.CustomDomain{Hostname: "www.example.test", ProjectId: "p"}
	meta := Metadata{Name: "www.example.test", Project: "shop", Environment: "prod"}

	_, err := ExportResource(KindCustomDomain, live, meta, nil)
	require.Error(t, err, "a document without its target would not parse back")

	_, err = ExportResource(KindCustomDomain, live, meta, map[string]string{"application": "web", "function": "hook"})
	require.Error(t, err)

	roundTrip(t, KindCustomDomain, live, meta, map[string]string{"application": "web"})
}

func TestExportResource_ShowsTheManagerAsAComment(t *testing.T) {
	// Arrange
	live := &pubsubv1.Topic{Name: "orders", Labels: map[string]string{managedKey: "shop"}}

	// Act
	out, err := ExportResource(KindTopic, live, Metadata{Name: "orders", Project: "shop"}, nil)

	// Assert
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(out), "# managed-by: shop\n"))
	assert.NotContains(t, string(out), "labels")
	_, err = Parse(strings.NewReader(string(out)))
	assert.NoError(t, err, "the exported document still parses")
}
