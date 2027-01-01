package manifest

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

const managedKey = "paas.dev/managed-by"

func labelsOf(t *testing.T, spec proto.Message) map[string]string {
	t.Helper()
	m := spec.ProtoReflect()
	fd := m.Descriptor().Fields().ByName("labels")
	require.NotNil(t, fd)
	out := map[string]string{}
	m.Get(fd).Map().Range(func(k protoreflect.MapKey, v protoreflect.Value) bool {
		out[k.String()] = v.String()
		return true
	})
	return out
}

func TestMark(t *testing.T) {
	appRes := func() Resolved {
		return envScoped(resolved(KindApplication, "web", &applicationv1.CreateApplicationRequest{DisplayName: "Web"}, nil))
	}
	liveApp := func(labels map[string]string) *applicationv1.Application {
		return &applicationv1.Application{Name: "web", DisplayName: "Web", Labels: labels}
	}

	t.Run("marks a resource that does not exist yet", func(t *testing.T) {
		got := Marking{Manager: "shop"}.Apply(appRes(), nil)

		assert.Equal(t, map[string]string{managedKey: "shop"}, labelsOf(t, got.Spec))
	})

	t.Run("leaves an unmarked live resource unmarked without adopt", func(t *testing.T) {
		got := Marking{Manager: "shop"}.Apply(appRes(), liveApp(nil))

		assert.Empty(t, labelsOf(t, got.Spec))
	})

	t.Run("marks an unmarked live resource with adopt", func(t *testing.T) {
		got := Marking{Manager: "shop", Adopt: true}.Apply(appRes(), liveApp(nil))

		assert.Equal(t, map[string]string{managedKey: "shop"}, labelsOf(t, got.Spec))
	})

	t.Run("keeps the mark of the same manager", func(t *testing.T) {
		got := Marking{Manager: "shop"}.Apply(appRes(), liveApp(map[string]string{managedKey: "shop"}))

		assert.Equal(t, map[string]string{managedKey: "shop"}, labelsOf(t, got.Spec))
	})

	t.Run("never takes over a resource marked by another manager", func(t *testing.T) {
		got := Marking{Manager: "shop", Adopt: true}.Apply(appRes(), liveApp(map[string]string{managedKey: "other"}))

		assert.Empty(t, labelsOf(t, got.Spec))
	})

	t.Run("does nothing without a manager", func(t *testing.T) {
		got := Marking{}.Apply(appRes(), nil)

		assert.Empty(t, labelsOf(t, got.Spec))
	})

	t.Run("does not modify the declared spec", func(t *testing.T) {
		res := appRes()

		Marking{Manager: "shop"}.Apply(res, nil)

		assert.Empty(t, res.Spec.(*applicationv1.CreateApplicationRequest).Labels)
	})

	t.Run("skips a Config, which has no labels", func(t *testing.T) {
		res := envScoped(resolved(KindConfig, "app", &configv1.CreateConfigRevisionRequest{}, nil))

		got := Marking{Manager: "shop"}.Apply(res, nil)

		assert.True(t, proto.Equal(res.Spec, got.Spec))
	})
}

func TestMarkIsPlannedAsALabelsUpdate(t *testing.T) {
	spec := &applicationv1.CreateApplicationRequest{DisplayName: "Web"}
	live := &applicationv1.Application{Name: "web", DisplayName: "Web", ApplicationId: "a1"}
	f := &fakeFinder{live: map[string]proto.Message{"Application/web": live}}
	rs := []Resolved{envScoped(resolved(KindApplication, "web", spec, nil))}

	t.Run("an unmarked resource is left alone without adopt", func(t *testing.T) {
		plan, err := BuildPlan(context.Background(), f, rs, Marking{Manager: "shop"})

		require.NoError(t, err)
		assert.Equal(t, ActionNone, plan.Entries[0].Change.Action)
	})

	t.Run("adopt plans an update of labels only", func(t *testing.T) {
		plan, err := BuildPlan(context.Background(), f, rs, Marking{Manager: "shop", Adopt: true})

		require.NoError(t, err)
		assert.Equal(t, ActionUpdate, plan.Entries[0].Change.Action)
		assert.Equal(t, []string{"labels"}, plan.Entries[0].Change.Paths)
	})

	t.Run("warns when another manager owns the resource", func(t *testing.T) {
		other := proto.Clone(live).(*applicationv1.Application)
		other.Labels = map[string]string{managedKey: "other"}
		f := &fakeFinder{live: map[string]proto.Message{"Application/web": other}}

		plan, err := BuildPlan(context.Background(), f, rs, Marking{Manager: "shop", Adopt: true})

		require.NoError(t, err)
		assert.Equal(t, ActionNone, plan.Entries[0].Change.Action)
		require.NotEmpty(t, plan.Entries[0].Warnings)
		assert.Contains(t, plan.Entries[0].Warnings[0], `"other"`)
	})
}

func TestUpdateRequestForLabelsOnlyKinds(t *testing.T) {
	t.Run("a Bucket is updated by name", func(t *testing.T) {
		res := resolved(KindBucket, "assets", &storagev1.CreateBucketRequest{Labels: map[string]string{managedKey: "shop"}}, nil)
		live := &storagev1.Bucket{Name: "assets"}

		req, err := UpdateRequest(res, live, Change{Action: ActionUpdate, Paths: []string{"labels"}})

		require.NoError(t, err)
		got := req.(*storagev1.UpdateBucketRequest)
		assert.Equal(t, "p1", got.ProjectId)
		assert.Equal(t, "assets", got.BucketName)
		assert.Equal(t, []string{"labels"}, got.UpdateMask.Paths)
		assert.Equal(t, map[string]string{managedKey: "shop"}, got.Resource.Labels)
	})

	t.Run("a CustomDomain is updated by id", func(t *testing.T) {
		res := resolved(KindCustomDomain, "www.example.com", &routingv1.CreateCustomDomainRequest{Labels: map[string]string{managedKey: "shop"}}, nil)
		live := &routingv1.CustomDomain{CustomDomainId: "d1"}

		req, err := UpdateRequest(res, live, Change{Action: ActionUpdate, Paths: []string{"labels"}})

		require.NoError(t, err)
		got := req.(*routingv1.UpdateCustomDomainRequest)
		assert.Equal(t, "d1", got.CustomDomainId)
		assert.Equal(t, map[string]string{managedKey: "shop"}, got.Resource.Labels)
	})

	t.Run("an Environment keeps its labels through Create", func(t *testing.T) {
		res := resolved(KindEnvironment, "prod", &projectv1.CreateEnvironmentRequest{Labels: map[string]string{managedKey: "shop"}}, nil)

		req, err := CreateRequest(res, nil)

		require.NoError(t, err)
		assert.Equal(t, map[string]string{managedKey: "shop"}, req.(*projectv1.CreateEnvironmentRequest).Labels)
	})
}

func TestParseRejectsLabelsInSpec(t *testing.T) {
	_, err := Parse(strings.NewReader("apiVersion: minerva.dev/v1\nkind: Topic\nmetadata:\n  name: orders\n  project: shop\nspec:\n  labels:\n    a: b\n"))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "spec.labels")
}

func TestApplyMarksWhatItWrites(t *testing.T) {
	ctx := context.Background()
	opts := fastOpts
	opts.Marking = Marking{Manager: "shop"}

	t.Run("a created resource carries the manager label", func(t *testing.T) {
		c := newCluster(nil)

		_, err := Apply(ctx, c, c, topicAndSub(), opts)

		require.NoError(t, err)
		for _, req := range c.requests {
			assert.Equal(t, map[string]string{managedKey: "shop"}, labelsOf(t, req))
		}
	})

	t.Run("adopt writes the label onto an existing unmarked resource", func(t *testing.T) {
		c := newCluster(map[string]proto.Message{"Topic/orders": activeTopic()})
		adopt := opts
		adopt.Marking.Adopt = true

		res, err := Apply(ctx, c, c, topicAndSub()[:1], adopt)

		require.NoError(t, err)
		assert.Equal(t, []Status{StatusUpdated}, statuses(res))
		upd := c.requests[0].(*pubsubv1.UpdateTopicRequest)
		assert.Equal(t, []string{"labels"}, upd.UpdateMask.Paths)
		assert.Equal(t, map[string]string{managedKey: "shop"}, upd.Resource.Labels)
	})

	t.Run("without adopt an existing unmarked resource is not touched", func(t *testing.T) {
		c := newCluster(map[string]proto.Message{"Topic/orders": activeTopic()})

		res, err := Apply(ctx, c, c, topicAndSub()[:1], opts)

		require.NoError(t, err)
		assert.Equal(t, []Status{StatusUnchanged}, statuses(res))
		assert.Empty(t, c.calls)
	})
}

func TestDefaultManager(t *testing.T) {
	a := Resolved{ProjectID: "p1"}
	b := Resolved{ProjectID: "p2"}

	t.Run("is one identifier per Project", func(t *testing.T) {
		got, err := DefaultManager([]Resolved{a, a})

		require.NoError(t, err)
		assert.Equal(t, "project-p1", got)
	})

	t.Run("fails when the manifest spans Projects", func(t *testing.T) {
		_, err := DefaultManager([]Resolved{a, b})

		assert.ErrorContains(t, err, "--manager")
	})

	t.Run("is empty for an empty manifest", func(t *testing.T) {
		got, err := DefaultManager(nil)

		require.NoError(t, err)
		assert.Empty(t, got)
	})
}
