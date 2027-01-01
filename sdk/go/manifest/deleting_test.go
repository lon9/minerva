package manifest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

func deletingTopic() map[string]proto.Message {
	return map[string]proto.Message{"Topic/orders": &pubsubv1.Topic{
		TopicId: "t1", Name: "orders",
		Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_DELETING},
	}}
}

func TestDeletingResources(t *testing.T) {
	declared := []Resolved{resolved(KindTopic, "orders", &pubsubv1.CreateTopicRequest{}, nil)}

	t.Run("a plan refuses a resource that is still being deleted", func(t *testing.T) {
		_, err := BuildPlan(context.Background(), &fakeFinder{live: deletingTopic()}, declared, Marking{})

		var deleting *DeletingError
		require.ErrorAs(t, err, &deleting)
		assert.Contains(t, err.Error(), `Topic "orders" is being deleted`)
	})

	t.Run("kinds with their own status message are covered", func(t *testing.T) {
		live := map[string]proto.Message{"KVStore/cache": &kvv1.KVStore{Name: "cache", Status: &kvv1.KVStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_DELETING}}}
		rs := []Resolved{envScoped(resolved(KindKV, "cache", &kvv1.CreateKVStoreRequest{}, nil))}

		_, err := BuildPlan(context.Background(), &fakeFinder{live: live}, rs, Marking{})

		var deleting *DeletingError
		require.ErrorAs(t, err, &deleting)
	})

	t.Run("an apply writes nothing over it", func(t *testing.T) {
		c := newCluster(deletingTopic())

		_, err := Apply(context.Background(), c, c, declared, fastOpts)

		var deleting *DeletingError
		require.ErrorAs(t, err, &deleting)
	})
}
