package manifest

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	configv1 "github.com/lon9/minerva/proto/paas/config/v1"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

// fakeFinder serves live resources keyed by "Kind/name" and records the
// refIDs each Find was given.
type fakeFinder struct {
	live    map[string]proto.Message
	refSeen map[string]map[string]string
}

func (f *fakeFinder) Find(_ context.Context, res Resolved, refIDs map[string]string) (proto.Message, error) {
	if f.refSeen == nil {
		f.refSeen = map[string]map[string]string{}
	}
	key := string(res.Kind) + "/" + res.Metadata.Name
	f.refSeen[key] = refIDs
	if res.EnvironmentPending {
		return nil, nil
	}
	return f.live[key], nil
}

func resolved(kind Kind, name string, spec proto.Message, refs map[string]string) Resolved {
	return Resolved{
		Kind: kind, Metadata: Metadata{Name: name, Project: "shop"}, Spec: spec, Refs: refs,
		ProjectID: "p1",
	}
}

func envScoped(r Resolved) Resolved {
	r.Metadata.Environment = "prod"
	r.EnvironmentID = "e1"
	return r
}

func TestBuildPlan(t *testing.T) {
	topicSpec := &pubsubv1.CreateTopicRequest{RetentionSeconds: 3600}
	subSpec := &pubsubv1.CreateSubscriptionRequest{MaxDeliver: 5}
	appSpec := &applicationv1.CreateApplicationRequest{DisplayName: "Web"}

	t.Run("creates everything when nothing exists, topic pending for its subscription", func(t *testing.T) {
		// Arrange
		f := &fakeFinder{}
		rs := []Resolved{
			resolved(KindTopic, "orders", topicSpec, nil),
			resolved(KindSubscription, "billing", subSpec, map[string]string{"topic": "orders"}),
		}

		// Act
		plan, err := BuildPlan(context.Background(), f, rs, Marking{})

		// Assert
		require.NoError(t, err)
		require.Len(t, plan.Entries, 2)
		assert.Equal(t, ActionCreate, plan.Entries[0].Change.Action)
		assert.Equal(t, ActionCreate, plan.Entries[1].Change.Action)
		assert.Empty(t, f.refSeen["Subscription/billing"]["topic"], "a topic still to be created has no id")
	})

	t.Run("reports no change on a matching live state", func(t *testing.T) {
		f := &fakeFinder{live: map[string]proto.Message{
			"Topic/orders":         &pubsubv1.Topic{TopicId: "t1", Name: "orders", RetentionSeconds: 3600},
			"Subscription/billing": &pubsubv1.Subscription{SubscriptionId: "s1", Name: "billing", MaxDeliver: 5},
		}}
		rs := []Resolved{
			resolved(KindTopic, "orders", topicSpec, nil),
			resolved(KindSubscription, "billing", subSpec, map[string]string{"topic": "orders"}),
		}

		plan, err := BuildPlan(context.Background(), f, rs, Marking{})

		require.NoError(t, err)
		assert.False(t, plan.HasChanges())
		assert.Equal(t, "t1", f.refSeen["Subscription/billing"]["topic"], "the declared topic's live id feeds the subscription lookup")
	})

	t.Run("resolves a reference to a resource outside the manifest through the finder", func(t *testing.T) {
		f := &fakeFinder{live: map[string]proto.Message{
			"Topic/orders": &pubsubv1.Topic{TopicId: "t9", Name: "orders"},
		}}
		rs := []Resolved{resolved(KindSubscription, "billing", subSpec, map[string]string{"topic": "orders"})}

		plan, err := BuildPlan(context.Background(), f, rs, Marking{})

		require.NoError(t, err)
		assert.Equal(t, ActionCreate, plan.Entries[0].Change.Action)
		assert.Equal(t, "t9", f.refSeen["Subscription/billing"]["topic"])
	})

	t.Run("fails when a reference exists neither in the manifest nor live", func(t *testing.T) {
		rs := []Resolved{resolved(KindSubscription, "billing", subSpec, map[string]string{"topic": "ghost"})}

		_, err := BuildPlan(context.Background(), &fakeFinder{}, rs, Marking{})

		require.Error(t, err)
		assert.Contains(t, err.Error(), `"ghost"`)
	})

	t.Run("flags a replacement with a warning", func(t *testing.T) {
		f := &fakeFinder{live: map[string]proto.Message{
			"Application/web": &applicationv1.Application{Name: "web", Kind: applicationv1.ApplicationKind_APPLICATION_KIND_WORKER},
		}}
		spec := &applicationv1.CreateApplicationRequest{Kind: applicationv1.ApplicationKind_APPLICATION_KIND_WEB}

		plan, err := BuildPlan(context.Background(), f, []Resolved{envScoped(resolved(KindApplication, "web", spec, nil))}, Marking{})

		require.NoError(t, err)
		assert.Equal(t, ActionReplace, plan.Entries[0].Change.Action)
		require.NotEmpty(t, plan.Entries[0].Warnings)
		assert.Contains(t, plan.Entries[0].Warnings[0], "replace")
	})

	t.Run("treats an environment pending creation as nothing live", func(t *testing.T) {
		app := envScoped(resolved(KindApplication, "web", appSpec, nil))
		app.EnvironmentPending, app.EnvironmentID = true, ""
		f := &fakeFinder{live: map[string]proto.Message{"Application/web": &applicationv1.Application{Name: "web"}}}

		plan, err := BuildPlan(context.Background(), f, []Resolved{app}, Marking{})

		require.NoError(t, err)
		assert.Equal(t, ActionCreate, plan.Entries[0].Change.Action)
	})
}

func TestWarningsFor(t *testing.T) {
	topic := func(retention, maxBytes int64) proto.Message {
		return &pubsubv1.Topic{RetentionSeconds: retention, MaxBytes: maxBytes}
	}
	desired := func(retention, maxBytes int64) proto.Message {
		return &pubsubv1.CreateTopicRequest{RetentionSeconds: retention, MaxBytes: maxBytes}
	}
	update := func(paths ...string) Change { return Change{Action: ActionUpdate, Paths: paths} }
	tests := []struct {
		name    string
		kind    Kind
		change  Change
		desired proto.Message
		live    proto.Message
		want    string // substring of the first warning; "" for none
	}{
		{"database replacement loses data", KindDatabase, Change{Action: ActionReplace, Immutable: []string{"x"}}, nil, nil, "data"},
		{"kvstore replacement loses its contents", KindKV, Change{Action: ActionReplace, Immutable: []string{"x"}}, nil, nil, "data"},
		{"changing a kvstore plan empties it", KindKV, update("plan"), nil, nil, "empt"},
		{"changing a kvstore eviction policy empties it", KindKV, update("eviction_policy"), nil, nil, "empt"},
		{"renaming a kvstore keeps its contents", KindKV, update("display_name"), nil, nil, ""},
		{"volume replacement loses its files", KindVolume, Change{Action: ActionReplace, Immutable: []string{"x"}}, nil, nil, "data"},
		{"growing a volume keeps its files", KindVolume, update("size_gb"), nil, nil, ""},
		{"topic replacement loses messages", KindTopic, Change{Action: ActionReplace, Immutable: []string{"x"}}, nil, nil, "data"},
		{"lowering topic retention may discard messages", KindTopic, update("retention_seconds"), desired(3600, 0), topic(86400, 0), "discard"},
		{"lowering topic max bytes may discard messages", KindTopic, update("max_bytes"), desired(0, 1<<20), topic(0, 1<<30), "discard"},
		{"raising topic retention is safe", KindTopic, update("retention_seconds"), desired(172800, 0), topic(86400, 0), ""},
		{"raising topic max bytes is safe", KindTopic, update("max_bytes"), desired(0, 1<<30), topic(0, 1<<20), ""},
		{"updating a topic's max message size is safe", KindTopic, update("max_msg_bytes"), desired(0, 0), topic(86400, 0), ""},
		{"creation has no warning", KindDatabase, Change{Action: ActionCreate}, nil, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := warningsFor(tt.kind, tt.change, tt.desired, tt.live)

			if tt.want == "" {
				assert.Empty(t, got)
				return
			}
			require.NotEmpty(t, got)
			assert.Contains(t, strings.Join(got, "\n"), tt.want)
		})
	}
}

func samplePlan() Plan {
	return Plan{
		Entries: []Entry{
			{Resolved: resolved(KindTopic, "orders", nil, nil), Change: Change{Action: ActionCreate}},
			{Resolved: envScoped(resolved(KindApplication, "web", nil, nil)), Change: Change{Action: ActionUpdate, Paths: []string{"display_name"}}},
			{Resolved: envScoped(resolved(KindApplication, "api", nil, nil)), Change: Change{Action: ActionNone}},
		},
		Notes: []string{"a note"},
	}
}

func TestPlanWriteTable(t *testing.T) {
	var buf bytes.Buffer

	require.NoError(t, samplePlan().WriteTable(&buf))

	out := buf.String()
	assert.Contains(t, out, "orders")
	assert.Contains(t, out, "display_name")
	assert.Contains(t, out, "1 to create, 1 to update, 0 to replace, 1 unchanged")
	assert.Contains(t, out, "a note", "notes are shown")
}

func TestPlanWriteJSON(t *testing.T) {
	var buf bytes.Buffer

	require.NoError(t, samplePlan().WriteJSON(&buf))

	var got struct {
		Summary map[string]int `json:"summary"`
		Notes   []string       `json:"notes"`
		Entries []struct {
			Action      string   `json:"action"`
			Kind        string   `json:"kind"`
			Name        string   `json:"name"`
			Environment string   `json:"environment"`
			Paths       []string `json:"paths"`
		} `json:"entries"`
	}
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	require.Len(t, got.Entries, 3)
	assert.Equal(t, "update", got.Entries[1].Action)
	assert.Equal(t, []string{"display_name"}, got.Entries[1].Paths)
	assert.Equal(t, "prod", got.Entries[1].Environment)
	assert.Equal(t, 1, got.Summary["create"])
	assert.Equal(t, []string{"a note"}, got.Notes)
}

func TestKind_HoldsData(t *testing.T) {
	// Arrange / Act / Assert
	for _, k := range []Kind{KindDatabase, KindKV, KindTopic, KindSubscription, KindBucket, KindVolume} {
		assert.True(t, k.HoldsData(), k)
	}
	for _, k := range []Kind{KindApplication, KindFunction, KindJob, KindConfig, KindEnvironment, KindCustomDomain} {
		assert.False(t, k.HoldsData(), k)
	}
}

func TestBuildPlan_NamesTheSecretsAConfigWouldCopy(t *testing.T) {
	spec := &configv1.CreateConfigRevisionRequest{SecretRefs: []*configv1.SecretRef{
		{Name: "DB_PASSWORD", Secret: "prod-db", Version: 2},
	}}

	// Act
	plan, err := BuildPlan(context.Background(), &fakeFinder{}, []Resolved{resolved(KindConfig, "app", spec, nil)}, Marking{})

	// Assert
	require.NoError(t, err)
	require.Len(t, plan.Entries, 1)
	require.Len(t, plan.Entries[0].Warnings, 1)
	assert.Contains(t, plan.Entries[0].Warnings[0], "DB_PASSWORD <- secret prod-db version 2")
}

func TestVolumeAccessModeIsImmutableAndReplacesWithADataWarning(t *testing.T) {
	rwx := applicationv1.VolumeAccessMode_VOLUME_ACCESS_MODE_READ_WRITE_MANY
	rwo := applicationv1.VolumeAccessMode_VOLUME_ACCESS_MODE_READ_WRITE_ONCE
	live := &applicationv1.Volume{Name: "data", SizeGb: 5, AccessMode: rwo}

	changed, err := Compare(&applicationv1.CreateVolumeRequest{Name: "data", SizeGb: 5, AccessMode: rwx}, live)
	require.NoError(t, err)
	assert.Equal(t, ActionReplace, changed.Action)
	assert.Equal(t, []string{"access_mode"}, changed.Immutable)

	same, err := Compare(&applicationv1.CreateVolumeRequest{Name: "data", SizeGb: 5, AccessMode: rwo}, live)
	require.NoError(t, err)
	assert.Equal(t, ActionNone, same.Action)

	omitted, err := Compare(&applicationv1.CreateVolumeRequest{Name: "data", SizeGb: 5}, live)
	require.NoError(t, err)
	assert.Equal(t, ActionNone, omitted.Action, "an omitted accessMode must not force a replacement")
}
