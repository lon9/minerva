package devcluster

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/nats-io/nkeys"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/config"
	"github.com/lon9/minerva/pkg/natsaccount"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	paas "github.com/lon9/minerva/sdk/go"
	"github.com/lon9/minerva/sdk/go/auth"
)

const (
	pubsubServiceName = "pubsub"
	pubsubSettleWait  = 3 * time.Minute
	pubsubPoll        = 2 * time.Second
	// The tenant NATS Service the Kind stack installs (deploy/dev/cluster/stack-values).
	tenantNATSNamespace = "nats-tenant"
	tenantNATSService   = "nats-tenant"
	tenantNATSPort      = 4222
	portForwardWait     = 30 * time.Second
	serviceEnabledWait  = time.Minute
	deniedCallWait      = 5 * time.Second
	stackProfileEnv     = "MINERVA_DEV_STACK_PROFILE"
	// tenantNATSURLEnv names a client URL the host can reach when the tenant NATS runs on a
	// separate cluster (DEV_NATS_CLUSTER); the test then neither looks for the in-cluster Service
	// nor port-forwards to it.
	tenantNATSURLEnv = "MINERVA_DEV_TENANT_NATS_URL"
)

// kindProfile is the CLI profile that points at the Kind stack Gateway (the default profile is
// the goreman dev environment); MINERVA_DEV_STACK_PROFILE overrides it.
func kindProfile() string {
	if p := os.Getenv(stackProfileEnv); p != "" {
		return p
	}
	return "kind"
}

// pubsubStack is the SDK client for the Kind stack's Gateway (the `kind` CLI profile, so
// `minerva auth login --profile kind` must have been done) plus a local port-forward to the tenant NATS.
type pubsubStack struct {
	api     *paas.Client
	natsURL string
}

// connectPubsubStack skips unless the stack is reachable: kubeconfig, a logged-in CLI profile and
// the tenant NATS Service. Credentials are resolved by the CLI's own factory so a refresh works.
func connectPubsubStack(ctx context.Context, t *testing.T) *pubsubStack {
	t.Helper()
	c := connectCluster(t)
	externalNATS := os.Getenv(tenantNATSURLEnv)
	if _, err := c.typed.CoreV1().Services(tenantNATSNamespace).Get(ctx, tenantNATSService, metav1.GetOptions{}); err != nil && externalNATS == "" {
		t.Skipf("tenant NATS Service %s/%s is not installed (docs/todo/kind-stack-pubsub-implementation-todo.md): %v", tenantNATSNamespace, tenantNATSService, err)
	}
	api, err := (&cmdutil.Factory{
		ConfigPath:      config.DefaultConfigPath,
		CredentialsPath: auth.DefaultCredentialsPath,
		Profile:         kindProfile(),
	}).Client(ctx)
	if err != nil {
		t.Skipf("no usable minerva CLI profile for the Kind stack (is `stack.sh forward` running and `minerva auth login` done?): %v", err)
	}
	t.Cleanup(func() { _ = api.Close() })
	for _, err := range api.Organization.ListOrganizations(ctx) {
		if err != nil {
			t.Skipf("the minerva CLI profile cannot call the Kind stack Gateway (run `minerva auth login --profile kind`): %v", err)
		}
		break
	}
	if externalNATS != "" {
		return &pubsubStack{api: api, natsURL: externalNATS}
	}
	return &pubsubStack{api: api, natsURL: portForwardTenantNATS(t)}
}

// portForwardTenantNATS reaches the tenant NATS by port-forward and returns its client URL.
func portForwardTenantNATS(t *testing.T) string {
	t.Helper()
	return "nats://" + portForwardService(t, tenantNATSNamespace, tenantNATSService, tenantNATSPort)
}

// portForwardService starts `kubectl port-forward` to a Service on a free local port, stops it
// when the test ends and returns the 127.0.0.1:port it listens on.
func portForwardService(t *testing.T, namespace, service string, servicePort int) string {
	t.Helper()
	kubeconfig := os.Getenv(kubeconfigEnv)
	if kubeconfig == "" {
		home, err := os.UserHomeDir()
		require.NoError(t, err)
		kubeconfig = filepath.Join(home, ".local/state/minerva/dev-cluster/kubeconfig")
	}
	port := freeLocalPort(t)
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, "kubectl", "--kubeconfig", kubeconfig, "-n", namespace,
		"port-forward", "svc/"+service, fmt.Sprintf("%d:%d", port, servicePort))
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { cancel(); _ = cmd.Wait() })

	ready := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "Forwarding from") {
				close(ready)
				return
			}
		}
	}()
	select {
	case <-ready:
	case <-time.After(portForwardWait):
		t.Fatalf("kubectl port-forward to svc/%s did not become ready", service)
	}
	return fmt.Sprintf("127.0.0.1:%d", port)
}

func freeLocalPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// newProject creates a Project in the caller's first Organization with PubSub enabled and deletes
// it when the test ends.
func (s *pubsubStack) newProject(ctx context.Context, t *testing.T) string {
	t.Helper()
	var organizationID string
	for org, err := range s.api.Organization.ListOrganizations(ctx) {
		require.NoError(t, err)
		organizationID = org.OrganizationId
		break
	}
	require.NotEmpty(t, organizationID, "the logged-in user belongs to no Organization")

	project, err := s.api.Project.CreateProject(ctx, fmt.Sprintf("e2e-pubsub-%d", time.Now().UnixNano()%1_000_000), organizationID)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.api.Project.DeleteProject(context.Background(), project.ProjectId) })
	_, err = s.api.Project.EnableService(ctx, project.ProjectId, pubsubServiceName)
	require.NoError(t, err)
	return project.ProjectId
}

func (s *pubsubStack) activeTopic(ctx context.Context, t *testing.T, projectID, name string) *pubsubv1.Topic {
	t.Helper()
	// EnableService reaches IAM asynchronously; until then the permission check answers
	// FailedPrecondition ("service not enabled").
	var topic *pubsubv1.Topic
	require.Eventually(t, func() bool {
		var err error
		topic, err = s.api.PubSub.CreateTopic(connecttest.WithRequest(t, ctx, &pubsubv1.CreateTopicRequest{ProjectId: projectID, Name: name}))
		if status.Code(err) == codes.FailedPrecondition {
			return false
		}
		require.NoError(t, err)
		return true
	}, serviceEnabledWait, pubsubPoll, "pubsub never became enabled on project %s", projectID)
	require.Eventually(t, func() bool {
		got, err := s.api.PubSub.GetTopic(ctx, projectID, topic.TopicId)
		return err == nil && got.GetStatus().GetPhase() == commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE
	}, pubsubSettleWait, pubsubPoll, "topic %s never became ACTIVE", name)
	return topic
}

func (s *pubsubStack) activeSubscription(ctx context.Context, t *testing.T, projectID, topicID, name string) *pubsubv1.Subscription {
	t.Helper()
	sub, err := s.api.PubSub.CreateSubscription(connecttest.WithRequest(t, ctx, &pubsubv1.CreateSubscriptionRequest{ProjectId: projectID, TopicId: topicID, Name: name}))
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		got, err := s.api.PubSub.GetSubscription(ctx, projectID, sub.SubscriptionId)
		return err == nil && got.GetStatus().GetPhase() == commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE
	}, pubsubSettleWait, pubsubPoll, "subscription %s never became ACTIVE", name)
	return sub
}

// natsJetStream connects with a credential the PubSub Service issued for a fresh NKey.
func (s *pubsubStack) natsJetStream(ctx context.Context, t *testing.T, req *pubsubv1.IssueCredentialsRequest) jetstream.JetStream {
	t.Helper()
	return s.natsJetStreamWith(ctx, t, req)
}

// natsJetStreamWith is natsJetStream with extra connection options (TLS for the Traefik route).
func (s *pubsubStack) natsJetStreamWith(ctx context.Context, t *testing.T, req *pubsubv1.IssueCredentialsRequest, extra ...nats.Option) jetstream.JetStream {
	t.Helper()
	kp, err := nkeys.CreateUser()
	require.NoError(t, err)
	pub, err := kp.PublicKey()
	require.NoError(t, err)
	seed, err := kp.Seed()
	require.NoError(t, err)

	req.UserPublicKey = pub
	cred, err := s.api.PubSub.IssueCredentials(connecttest.WithRequest(t, ctx, req))
	require.NoError(t, err)

	// cred.ServerUrl is the public route; the test reaches the same cluster by port-forward.
	opts := append([]nats.Option{nats.UserJWTAndSeed(cred.UserJwt, string(seed)), nats.CustomInboxPrefix(natsaccount.InboxPrefix(pub)), nats.Timeout(5 * time.Second)}, tenantNATSOptions(s.natsURL)...)
	opts = append(opts, extra...)
	conn, err := nats.Connect(s.natsURL, opts...)
	require.NoError(t, err)
	t.Cleanup(conn.Close)
	js, err := jetstream.New(conn)
	require.NoError(t, err)
	return js
}

// tenantNATSOptions are the options the URL itself calls for: a production tenant NATS (tls://,
// certificate checked against the system roots) is dialled TLS-first, as tenants are told to
// (ADR-0046). A dedicated NATS cluster also accepts INFO-first; the co-located SNI route does not.
func tenantNATSOptions(url string) []nats.Option {
	if strings.HasPrefix(url, "tls://") {
		return []nats.Option{nats.TLSHandshakeFirst()}
	}
	return nil
}

// A tls:// URL is a NATS reached from outside and is dialled TLS-first; the plaintext URL of the
// port-forward and of Kind's separate cluster must not be.
func TestTenantNATSOptions_TLSURLHandshakesFirst(t *testing.T) {
	for url, want := range map[string]bool{
		"tls://nats.example.test:4222": true,
		"nats://127.0.0.1:14222":       false,
	} {
		got := nats.GetDefaultOptions()
		for _, opt := range tenantNATSOptions(url) {
			require.NoError(t, opt(&got))
		}
		require.Equal(t, want, got.TLSHandshakeFirst, url)
	}
}

func publisherRequest(projectID, topicID string) *pubsubv1.IssueCredentialsRequest {
	return &pubsubv1.IssueCredentialsRequest{
		ProjectId: projectID, Role: pubsubv1.CredentialRole_CREDENTIAL_ROLE_PUBLISHER,
		Target: &pubsubv1.IssueCredentialsRequest_TopicId{TopicId: topicID},
	}
}

func subscriberRequest(projectID, subscriptionID string) *pubsubv1.IssueCredentialsRequest {
	return &pubsubv1.IssueCredentialsRequest{
		ProjectId: projectID, Role: pubsubv1.CredentialRole_CREDENTIAL_ROLE_SUBSCRIBER,
		Target: &pubsubv1.IssueCredentialsRequest_SubscriptionId{SubscriptionId: subscriptionID},
	}
}

// TestPubSubOnKindStack_PublishReachesSubscriberAndTenantsAreIsolated drives the real Gateway,
// pubsub-admin and nats-tenant of the Kind stack through the SDK: a message published with a
// PUBLISHER credential reaches the Subscription's Consumer, and another Project's credential
// sees only its own (empty) stream of the same name.
func TestPubSubOnKindStack_PublishReachesSubscriberAndTenantsAreIsolated(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	s := connectPubsubStack(ctx, t)
	projectA, projectB := s.newProject(ctx, t), s.newProject(ctx, t)
	topicA := s.activeTopic(ctx, t, projectA, "orders")
	subA := s.activeSubscription(ctx, t, projectA, topicA.TopicId, "billing")
	topicB := s.activeTopic(ctx, t, projectB, "orders")
	publisher := s.natsJetStream(ctx, t, publisherRequest(projectA, topicA.TopicId))
	subscriber := s.natsJetStream(ctx, t, subscriberRequest(projectA, subA.SubscriptionId))
	outsider := s.natsJetStream(ctx, t, publisherRequest(projectB, topicB.TopicId))

	// Act
	_, err := publisher.Publish(ctx, natsaccount.StreamSubject("orders"), []byte("hello-kind"))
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

	// Assert
	require.NoError(t, batch.Error())
	require.Equal(t, []string{"hello-kind"}, got)

	streamB, err := outsider.Stream(ctx, "orders")
	require.NoError(t, err)
	infoB, err := streamB.Info(ctx)
	require.NoError(t, err)
	require.Zero(t, infoB.State.Msgs, "Project B must not see Project A's message")
}

// TestPubSubOnKindStack_CredentialsDoNotReachOtherTopicsOfTheSameProject pins that an issued
// credential is scoped to the one Topic / Subscription it was issued for: with a PUBLISHER
// credential for "orders" a publish to "payments" never lands, and a SUBSCRIBER credential for
// the "orders" Subscription cannot read the "payments" Consumer (docs/todo/multi-cluster-helm-implementation-todo.md, 負の検証).
func TestPubSubOnKindStack_CredentialsDoNotReachOtherTopicsOfTheSameProject(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	s := connectPubsubStack(ctx, t)
	project := s.newProject(ctx, t)
	orders := s.activeTopic(ctx, t, project, "orders")
	payments := s.activeTopic(ctx, t, project, "payments")
	ordersSub := s.activeSubscription(ctx, t, project, orders.TopicId, "billing")
	paymentsSub := s.activeSubscription(ctx, t, project, payments.TopicId, "ledger")
	ordersPublisher := s.natsJetStream(ctx, t, publisherRequest(project, orders.TopicId))
	ordersSubscriber := s.natsJetStream(ctx, t, subscriberRequest(project, ordersSub.SubscriptionId))
	paymentsPublisher := s.natsJetStream(ctx, t, publisherRequest(project, payments.TopicId))

	// Act
	// The server drops a request it denies without replying, so bound the denied calls.
	deniedCtx, cancelDenied := context.WithTimeout(ctx, deniedCallWait)
	defer cancelDenied()
	_, publishOtherTopicErr := ordersPublisher.Publish(deniedCtx, natsaccount.StreamSubject("payments"), []byte("smuggled"))
	_, readOtherConsumerErr := ordersSubscriber.Consumer(deniedCtx, "payments", paymentsSub.Name)
	_, publishOwnTopicErr := ordersPublisher.Publish(ctx, natsaccount.StreamSubject("orders"), []byte("legit"))
	paymentsStream, err := paymentsPublisher.Stream(ctx, "payments")
	require.NoError(t, err)
	paymentsInfo, err := paymentsStream.Info(ctx)

	// Assert
	require.Error(t, publishOtherTopicErr, "a credential for orders must not publish to payments")
	require.Error(t, readOtherConsumerErr, "a credential for the orders Subscription must not read payments")
	require.NoError(t, publishOwnTopicErr, "control: the credential still works for its own Topic")
	require.NoError(t, err)
	require.Zero(t, paymentsInfo.State.Msgs, "nothing may have landed in payments")
}

// TestPubSubOnKindStack_CredentialsDoNotReachAnotherProjectsTopic pins that a credential issued
// for Project B cannot publish to, or even see, a Topic that exists only in Project A: the
// Accounts are separate, so "invoices" is unreachable from B and nothing lands in A's stream
// (docs/todo/multi-cluster-helm-implementation-todo.md, 負の検証).
func TestPubSubOnKindStack_CredentialsDoNotReachAnotherProjectsTopic(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	s := connectPubsubStack(ctx, t)
	projectA, projectB := s.newProject(ctx, t), s.newProject(ctx, t)
	invoicesA := s.activeTopic(ctx, t, projectA, "invoices")
	ordersB := s.activeTopic(ctx, t, projectB, "orders")
	publisherA := s.natsJetStream(ctx, t, publisherRequest(projectA, invoicesA.TopicId))
	publisherB := s.natsJetStream(ctx, t, publisherRequest(projectB, ordersB.TopicId))

	// Act
	deniedCtx, cancelDenied := context.WithTimeout(ctx, deniedCallWait)
	defer cancelDenied()
	_, publishOtherProjectErr := publisherB.Publish(deniedCtx, natsaccount.StreamSubject("invoices"), []byte("smuggled"))
	_, seeOtherProjectStreamErr := publisherB.Stream(deniedCtx, "invoices")
	_, publishOwnTopicErr := publisherB.Publish(ctx, natsaccount.StreamSubject("orders"), []byte("legit"))
	streamA, err := publisherA.Stream(ctx, "invoices")
	require.NoError(t, err)
	infoA, err := streamA.Info(ctx)

	// Assert
	require.Error(t, publishOtherProjectErr, "a credential for Project B must not publish to Project A's Topic")
	require.Error(t, seeOtherProjectStreamErr, "a credential for Project B must not see Project A's stream")
	require.NoError(t, publishOwnTopicErr, "control: the credential still works for its own Topic")
	require.NoError(t, err)
	require.Zero(t, infoA.State.Msgs, "nothing may have landed in Project A's stream")
}

const (
	tenantNATSTLSCAEnv     = "MINERVA_DEV_TENANT_NATS_TLS_CA_FILE"
	tenantNATSPublicName   = "nats.minerva.example"
	traefikNamespace       = "traefik"
	traefikTenantNATSPort  = 4222
	traefikConsumeFetchMax = 5 * time.Second
)

// TestPubSubOnKindStack_PublishAndConsumeThroughTraefikSNIPassthrough drives an issued PUBLISHER
// and SUBSCRIBER credential through Traefik's tenantnats entryPoint (TLS passthrough on
// HostSNI(nats.minerva.example), TLS-first), not the in-cluster Service. It needs nats-tenant
// installed with a certificate whose SAN is the public name; set MINERVA_DEV_TENANT_NATS_TLS_CA_FILE
// to that certificate (PEM) to run it.
func TestPubSubOnKindStack_PublishAndConsumeThroughTraefikSNIPassthrough(t *testing.T) {
	// Arrange
	caFile := os.Getenv(tenantNATSTLSCAEnv)
	if caFile == "" {
		t.Skipf("%s is not set (nats-tenant needs a TLS certificate for %s)", tenantNATSTLSCAEnv, tenantNATSPublicName)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	s := connectPubsubStack(ctx, t)
	s.natsURL = "tls://" + portForwardService(t, traefikNamespace, "traefik", traefikTenantNATSPort)
	project := s.newProject(ctx, t)
	topic := s.activeTopic(ctx, t, project, "orders")
	sub := s.activeSubscription(ctx, t, project, topic.TopicId, "billing")
	// The URL is the port-forward address, so the certificate is checked against the public name
	// the SNI route matches, not against 127.0.0.1.
	tlsOpts := []nats.Option{
		nats.RootCAs(caFile), nats.TLSHandshakeFirst(),
		nats.Secure(&tls.Config{ServerName: tenantNATSPublicName, MinVersion: tls.VersionTLS12}),
	}
	publisher := s.natsJetStreamWith(ctx, t, publisherRequest(project, topic.TopicId), tlsOpts...)
	subscriber := s.natsJetStreamWith(ctx, t, subscriberRequest(project, sub.SubscriptionId), tlsOpts...)

	// Act
	_, err := publisher.Publish(ctx, natsaccount.StreamSubject("orders"), []byte("hello-traefik"))
	require.NoError(t, err)
	consumer, err := subscriber.Consumer(ctx, "orders", "billing")
	require.NoError(t, err)
	batch, err := consumer.Fetch(1, jetstream.FetchMaxWait(traefikConsumeFetchMax))
	require.NoError(t, err)
	var got []string
	for msg := range batch.Messages() {
		got = append(got, string(msg.Data()))
		require.NoError(t, msg.Ack())
	}

	// Assert
	require.NoError(t, batch.Error())
	require.Equal(t, []string{"hello-traefik"}, got)
}
