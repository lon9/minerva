package manifest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
)

func named(kind Kind, name string, r Resolved) Resolved {
	r.Kind, r.Metadata.Name = kind, name
	return r
}

func TestCreateRequest_FillsIdentityScopeAndReferences(t *testing.T) {
	t.Run("sets project, environment and name on an environment-scoped kind", func(t *testing.T) {
		// Arrange
		res := named(KindApplication, "web", Resolved{
			Spec:      &applicationv1.CreateApplicationRequest{DisplayName: "Web"},
			ProjectID: "p1", EnvironmentID: "e1",
		})

		// Act
		got, err := CreateRequest(res, nil)

		// Assert
		require.NoError(t, err)
		req := got.(*applicationv1.CreateApplicationRequest)
		assert.Equal(t, "p1", req.ProjectId)
		assert.Equal(t, "e1", req.EnvironmentId)
		assert.Equal(t, "web", req.Name)
		assert.Equal(t, "Web", req.DisplayName)
	})

	t.Run("does not modify the declared spec", func(t *testing.T) {
		spec := &applicationv1.CreateApplicationRequest{DisplayName: "Web"}
		res := named(KindApplication, "web", Resolved{Spec: spec, ProjectID: "p1", EnvironmentID: "e1"})

		_, err := CreateRequest(res, nil)

		require.NoError(t, err)
		assert.Empty(t, spec.Name)
		assert.Empty(t, spec.ProjectId)
	})

	t.Run("turns a subscription's topic reference into topic_id", func(t *testing.T) {
		res := named(KindSubscription, "orders-sub", Resolved{
			Spec: &pubsubv1.CreateSubscriptionRequest{MaxDeliver: 5}, Refs: map[string]string{"topic": "orders"},
			ProjectID: "p1",
		})

		got, err := CreateRequest(res, map[string]string{"topic": "t-42"})

		require.NoError(t, err)
		req := got.(*pubsubv1.CreateSubscriptionRequest)
		assert.Equal(t, "t-42", req.TopicId)
		assert.Equal(t, "orders-sub", req.Name)
		assert.Equal(t, int32(5), req.MaxDeliver)
	})

	t.Run("sets the custom domain hostname and its oneof target", func(t *testing.T) {
		res := named(KindCustomDomain, "app.example.test", Resolved{
			Spec: &routingv1.CreateCustomDomainRequest{}, Refs: map[string]string{"function": "api"},
			ProjectID: "p1", EnvironmentID: "e1",
		})

		got, err := CreateRequest(res, map[string]string{"function": "f-1"})

		require.NoError(t, err)
		req := got.(*routingv1.CreateCustomDomainRequest)
		assert.Equal(t, "app.example.test", req.Hostname)
		assert.Equal(t, "f-1", req.GetFunctionId())
		assert.Empty(t, req.GetApplicationId())
	})

	t.Run("names a config revision by config_name", func(t *testing.T) {
		res := named(KindConfig, "web-config", Resolved{
			Spec:      &configv1.CreateConfigRevisionRequest{Data: map[string]string{"A": "1"}},
			ProjectID: "p1", EnvironmentID: "e1",
		})

		got, err := CreateRequest(res, nil)

		require.NoError(t, err)
		assert.Equal(t, "web-config", got.(*configv1.CreateConfigRevisionRequest).ConfigName)
	})

	t.Run("fails when a reference has no resolved id", func(t *testing.T) {
		res := named(KindSubscription, "s", Resolved{
			Spec: &pubsubv1.CreateSubscriptionRequest{}, Refs: map[string]string{"topic": "orders"},
			ProjectID: "p1",
		})

		_, err := CreateRequest(res, nil)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "topic")
	})

	t.Run("fails when the environment is not created yet", func(t *testing.T) {
		res := named(KindApplication, "web", Resolved{
			Spec:      &applicationv1.CreateApplicationRequest{},
			ProjectID: "p1", EnvironmentPending: true,
		})

		_, err := CreateRequest(res, nil)

		require.Error(t, err)
	})
}

func TestUpdateRequest(t *testing.T) {
	t.Run("sends only the changed paths with the live etag and id", func(t *testing.T) {
		// Arrange
		res := named(KindApplication, "web", Resolved{
			Spec: &applicationv1.CreateApplicationRequest{
				DisplayName: "New", Scaling: &applicationv1.ScalingPolicy{MinReplicas: 2, MaxReplicas: 4},
			},
			ProjectID: "p1", EnvironmentID: "e1",
		})
		live := &applicationv1.Application{ApplicationId: "a-1", Name: "web", DisplayName: "Old", Etag: "rv9"}

		// Act
		got, err := UpdateRequest(res, live, Change{Action: ActionUpdate, Paths: []string{"display_name", "scaling.min_replicas"}})

		// Assert
		require.NoError(t, err)
		req := got.(*applicationv1.UpdateApplicationRequest)
		assert.Equal(t, "p1", req.ProjectId)
		assert.Equal(t, "e1", req.EnvironmentId)
		assert.Equal(t, "a-1", req.ApplicationId)
		assert.Equal(t, "rv9", req.Resource.Etag)
		assert.Equal(t, "New", req.Resource.DisplayName)
		assert.Equal(t, int32(2), req.Resource.Scaling.MinReplicas)
		assert.Equal(t, int32(0), req.Resource.Scaling.MaxReplicas, "unlisted paths are not sent")
		assert.Equal(t, []string{"display_name", "scaling.min_replicas"}, req.UpdateMask.Paths)
	})

	t.Run("copies nested settings paths for a function", func(t *testing.T) {
		res := named(KindFunction, "api", Resolved{
			Spec: &functionv1.CreateFunctionRequest{
				Settings: &functionv1.FunctionSettings{Scaling: &functionv1.FunctionScaling{MaxInstances: 7}},
			},
			ProjectID: "p1", EnvironmentID: "e1",
		})
		live := &functionv1.Function{FunctionId: "f-1", Etag: "x"}

		got, err := UpdateRequest(res, live, Change{Action: ActionUpdate, Paths: []string{"settings.scaling.max_instances"}})

		require.NoError(t, err)
		req := got.(*functionv1.UpdateFunctionRequest)
		assert.Equal(t, "f-1", req.FunctionId)
		assert.Equal(t, int32(7), req.Resource.Settings.Scaling.MaxInstances)
	})

	t.Run("addresses a project-scoped topic by its id", func(t *testing.T) {
		res := named(KindTopic, "orders", Resolved{
			Spec:      &pubsubv1.CreateTopicRequest{RetentionSeconds: 3600},
			ProjectID: "p1",
		})
		live := &pubsubv1.Topic{TopicId: "t-1", Name: "orders", Etag: "e"}

		got, err := UpdateRequest(res, live, Change{Action: ActionUpdate, Paths: []string{"retention_seconds"}})

		require.NoError(t, err)
		req := got.(*pubsubv1.UpdateTopicRequest)
		assert.Equal(t, "t-1", req.TopicId)
		assert.Equal(t, int64(3600), req.Resource.RetentionSeconds)
	})

	t.Run("rejects an update for a kind that cannot be updated", func(t *testing.T) {
		res := named(KindCustomDomain, "app.example.test", Resolved{
			Spec: &routingv1.CreateCustomDomainRequest{}, ProjectID: "p1", EnvironmentID: "e1",
		})

		_, err := UpdateRequest(res, &routingv1.CustomDomain{CustomDomainId: "d"}, Change{Action: ActionUpdate, Paths: []string{"x"}})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "CustomDomain")
	})
}
