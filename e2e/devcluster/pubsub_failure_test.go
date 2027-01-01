package devcluster

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/natsaccount"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

// natsClusterKubeconfigEnv is the kubeconfig of the separate NATS cluster (DEV_NATS_CLUSTER); the
// failure tests skip without it because they stop things on purpose.
const natsClusterKubeconfigEnv = "MINERVA_DEV_NATS_CLUSTER_KUBECONFIG"

func kubectlScale(t *testing.T, kubeconfig, namespace, kind, name string, replicas string) {
	t.Helper()
	out, err := exec.Command("kubectl", "--kubeconfig", kubeconfig, "-n", namespace, "scale", kind, name, "--replicas="+replicas).CombinedOutput()
	require.NoError(t, err, string(out))
}

// TestPubSubOnKindStack_StoppingTheNATSClusterFailsOnlyPublishThenRecovers pins the failure
// matrix of the separate NATS cluster: while it is down, Topic / Subscription RPCs still succeed
// (the Platform owns the desired state), PublishMessage fails, and after it returns the Topic
// converges and publishing works again.
func TestPubSubOnKindStack_StoppingTheNATSClusterFailsOnlyPublishThenRecovers(t *testing.T) {
	natsKubeconfig := os.Getenv(natsClusterKubeconfigEnv)
	if natsKubeconfig == "" {
		t.Skipf("%s is not set (the separate NATS cluster's kubeconfig)", natsClusterKubeconfigEnv)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	s := connectPubsubStack(ctx, t)
	project := s.newProject(ctx, t)
	topic := s.activeTopic(ctx, t, project, "orders")
	_, err := s.api.PubSub.PublishMessage(ctx, project, topic.TopicId, []byte("before"), nil)
	require.NoError(t, err)

	kubectlScale(t, natsKubeconfig, tenantNATSNamespace, "statefulset", "nats-tenant", "0")
	t.Cleanup(func() { kubectlScale(t, natsKubeconfig, tenantNATSNamespace, "statefulset", "nats-tenant", "1") })
	time.Sleep(10 * time.Second)

	// RPCs that only touch the Platform's state keep working.
	_, err = s.api.PubSub.GetTopic(ctx, project, topic.TopicId)
	require.NoError(t, err, "GetTopic must not need the NATS cluster")
	_, err = s.api.PubSub.CreateTopic(connecttest.WithRequest(t, ctx, &pubsubv1.CreateTopicRequest{ProjectId: project, Name: "during-outage"}))
	require.NoError(t, err, "CreateTopic records desired state without the NATS cluster")
	_, err = s.api.PubSub.PublishMessage(ctx, project, topic.TopicId, []byte("during"), nil)
	require.Error(t, err, "PublishMessage needs the NATS cluster")
	t.Logf("PublishMessage during the outage: %v", err)

	kubectlScale(t, natsKubeconfig, tenantNATSNamespace, "statefulset", "nats-tenant", "1")
	require.Eventually(t, func() bool {
		_, err := s.api.PubSub.PublishMessage(ctx, project, topic.TopicId, []byte("after"), nil)
		return err == nil
	}, pubsubSettleWait, pubsubPoll, "publishing never recovered")
}

// TestPubSubOnKindStack_StoppingThePlatformKeepsIssuedCredentialsWorking pins that a credential
// already issued keeps publishing and consuming while pubsub-admin is down: the data path is the
// NATS cluster alone.
func TestPubSubOnKindStack_StoppingThePlatformKeepsIssuedCredentialsWorking(t *testing.T) {
	platformKubeconfig := os.Getenv(kubeconfigEnv)
	if platformKubeconfig == "" {
		home, err := os.UserHomeDir()
		require.NoError(t, err)
		platformKubeconfig = filepath.Join(home, ".local/state/minerva/dev-cluster/kubeconfig")
	}
	if os.Getenv(natsClusterKubeconfigEnv) == "" {
		t.Skipf("%s is not set (opt in to the failure tests)", natsClusterKubeconfigEnv)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	s := connectPubsubStack(ctx, t)
	project := s.newProject(ctx, t)
	topic := s.activeTopic(ctx, t, project, "orders")
	sub := s.activeSubscription(ctx, t, project, topic.TopicId, "billing")
	publisher := s.natsJetStream(ctx, t, publisherRequest(project, topic.TopicId))
	subscriber := s.natsJetStream(ctx, t, subscriberRequest(project, sub.SubscriptionId))

	kubectlScale(t, platformKubeconfig, "pubsub", "deployment", "pubsub-admin", "0")
	t.Cleanup(func() { kubectlScale(t, platformKubeconfig, "pubsub", "deployment", "pubsub-admin", "1") })
	time.Sleep(10 * time.Second)

	_, err := publisher.Publish(ctx, natsaccount.StreamSubject("orders"), []byte("while-platform-down"))
	require.NoError(t, err)
	consumer, err := subscriber.Consumer(ctx, "orders", "billing")
	require.NoError(t, err)
	batch, err := consumer.Fetch(1, jetstream.FetchMaxWait(5*time.Second))
	require.NoError(t, err)
	var got []string
	for msg := range batch.Messages() {
		got = append(got, string(msg.Data()))
		require.NoError(t, msg.Ack())
	}
	require.Equal(t, []string{"while-platform-down"}, got)
}
