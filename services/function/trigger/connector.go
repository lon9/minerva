package trigger

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"net/http"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/nats-io/nkeys"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/natsinbox"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

// ErrSubscriptionNotFound means no ACTIVE Topic/Subscription of that name
// exists in the Project. The Manager retries, so creating the Subscription
// later makes the trigger start.
var ErrSubscriptionNotFound = errors.New("trigger: no active topic and subscription with that name in the project")

// PubSubAPI is the part of PubSub Service's client the dispatcher uses. The
// dispatcher is an ordinary subscriber of the Project (ADR-0110): it holds no
// privileged route, only the RoleBinding the Function service granted its
// service group.
type PubSubAPI interface {
	ListTopics(ctx context.Context, projectID string) iter.Seq2[*pubsubv1.Topic, error]
	ListSubscriptions(ctx context.Context, projectID, topicID string) iter.Seq2[*pubsubv1.Subscription, error]
	IssueCredentials(ctx context.Context, req *pubsubv1.IssueCredentialsRequest) (*pubsubv1.IssueCredentialsResponse, error)
}

// DialFunc connects to NATS with a user JWT, signing the server's nonce with
// the matching private key. The connection must reply on inboxPrefix (the
// credential only lets it subscribe there, see natsaccount.InboxPrefix).
type DialFunc func(serverURL, userJWT, inboxPrefix string, sign nats.SignatureHandler) (*nats.Conn, error)

// Connector serves one trigger: it resolves the names to ids, mints a
// short-lived SUBSCRIBER credential with a fresh NKey, runs a Runner on the
// Consumer and swaps the credential before it expires.
type Connector struct {
	PubSub        PubSubAPI
	Dial          DialFunc
	HTTPClient    *http.Client
	FunctionURL   func(Spec) string
	CredentialTTL time.Duration
	// RenewBefore is how long before expiry the connection is replaced.
	RenewBefore time.Duration
	FetchWait   time.Duration
	NakDelay    time.Duration
	CallTimeout time.Duration
	// Metrics is handed to every Runner; nil discards the reports.
	Metrics Metrics
	// Reporter is told when the trigger is running and when a message is
	// dropped; nil discards both.
	Reporter Reporter
	Logger   *slog.Logger
}

// Start implements StartFunc.
func (c *Connector) Start(ctx context.Context, spec Spec) error {
	subscriptionID, err := c.resolveSubscription(ctx, spec)
	if err != nil {
		return err
	}
	for ctx.Err() == nil {
		if err := c.serveOneCredential(ctx, spec, subscriptionID); err != nil {
			return err
		}
	}
	return nil
}

// serveOneCredential runs until the credential nears expiry (returning nil so
// the caller mints a new one), ctx ends, or the trigger fails.
func (c *Connector) serveOneCredential(ctx context.Context, spec Spec, subscriptionID string) error {
	kp, err := nkeys.CreateUser()
	if err != nil {
		return fmt.Errorf("trigger: create nkey: %w", err)
	}
	pub, err := kp.PublicKey()
	if err != nil {
		return fmt.Errorf("trigger: nkey public key: %w", err)
	}
	cred, err := c.PubSub.IssueCredentials(ctx, &pubsubv1.IssueCredentialsRequest{
		ProjectId:     spec.ProjectID,
		Role:          pubsubv1.CredentialRole_CREDENTIAL_ROLE_SUBSCRIBER,
		Target:        &pubsubv1.IssueCredentialsRequest_SubscriptionId{SubscriptionId: subscriptionID},
		UserPublicKey: pub,
		TtlSeconds:    int64(c.CredentialTTL / time.Second),
	})
	if err != nil {
		return fmt.Errorf("trigger: issue credentials: %w", err)
	}
	conn, err := c.Dial(cred.GetServerUrl(), cred.GetUserJwt(), natsinbox.Prefix(pub), kp.Sign)
	if err != nil {
		return fmt.Errorf("trigger: connect to nats: %w", err)
	}
	defer conn.Close()
	js, err := jetstream.New(conn)
	if err != nil {
		return fmt.Errorf("trigger: jetstream: %w", err)
	}
	consumer, err := js.Consumer(ctx, spec.Topic, spec.Subscription)
	if err != nil {
		if errors.Is(err, jetstream.ErrConsumerNotFound) || errors.Is(err, jetstream.ErrStreamNotFound) {
			return ErrConsumerGone
		}
		return fmt.Errorf("trigger: open consumer: %w", err)
	}
	reporter := c.Reporter
	if reporter == nil {
		reporter = nopReporter{}
	}
	reporter.Report(ctx, spec.Key, Status{State: paasv1beta1.FunctionTriggerRunning})
	runCtx, cancel := context.WithDeadline(ctx, cred.GetExpireTime().AsTime().Add(-c.RenewBefore))
	defer cancel()
	// The client stops reconnecting after its MaxReconnects and closes the
	// connection for good; pulling on it would fail until the credential
	// expires. Ending the run returns nil, so Start mints a new credential and
	// dials again (a failing dial then goes through the Manager's retry delay).
	conn.SetClosedHandler(func(*nats.Conn) { cancel() })
	if conn.IsClosed() { // closed before the handler was set
		cancel()
	}
	runner := Runner{
		Consumer: consumer,
		Delivery: Delivery{
			Client:  c.HTTPClient,
			URL:     c.FunctionURL(spec),
			Source:  "/projects/" + spec.ProjectID + "/topics/" + spec.Topic,
			Timeout: c.CallTimeout,
		},
		BatchSize: spec.BatchSize,
		FetchWait: c.FetchWait,
		NakDelay:  c.NakDelay,
		Metrics:   c.Metrics,
		Exhausted: func() { reporter.Dropped(ctx, spec.Key) },
		Logger:    c.Logger,
	}
	return runner.Run(runCtx)
}

func (c *Connector) resolveSubscription(ctx context.Context, spec Spec) (string, error) {
	var topicID string
	for topic, err := range c.PubSub.ListTopics(ctx, spec.ProjectID) {
		if err != nil {
			return "", fmt.Errorf("trigger: list topics: %w", err)
		}
		if topic.GetName() == spec.Topic && topic.GetStatus().GetPhase() == commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE {
			topicID = topic.GetTopicId()
			break
		}
	}
	if topicID == "" {
		return "", ErrSubscriptionNotFound
	}
	for sub, err := range c.PubSub.ListSubscriptions(ctx, spec.ProjectID, topicID) {
		if err != nil {
			return "", fmt.Errorf("trigger: list subscriptions: %w", err)
		}
		if sub.GetName() == spec.Subscription && sub.GetStatus().GetPhase() == commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE {
			return sub.GetSubscriptionId(), nil
		}
	}
	return "", ErrSubscriptionNotFound
}
