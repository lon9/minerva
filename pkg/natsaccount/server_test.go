package natsaccount_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/nats-io/nkeys"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/natsaccount"
)

// natsEnv is an embedded nats-server in operator mode (trusting the test
// signer's operator key) with JetStream, holding one Project Account.
type natsEnv struct {
	t      *testing.T
	srv    *server.Server
	signer *natsaccount.KeySigner
	keys   natsaccount.AccountKeys
	spec   natsaccount.AccountSpec
	admin  nats.Option
}

func startNATS(t *testing.T, revoked map[string]time.Time) *natsEnv {
	t.Helper()
	ctx := context.Background()
	signer, _ := newSigner(t)
	spec, keys := newAccountSpec(t, signer)
	spec.Revocations = revoked

	sysKeys, err := signer.NewAccountKeys(ctx)
	require.NoError(t, err)
	sysJWT, err := signer.SignAccount(ctx, jwt.NewAccountClaims(sysKeys.AccountPublicKey))
	require.NoError(t, err)
	accountJWT, err := natsaccount.EncodeAccountJWT(ctx, signer, spec, time.Now())
	require.NoError(t, err)

	resolver := &server.MemAccResolver{}
	require.NoError(t, resolver.Store(sysKeys.AccountPublicKey, sysJWT))
	require.NoError(t, resolver.Store(keys.AccountPublicKey, accountJWT))
	operatorClaims := jwt.NewOperatorClaims(signer.OperatorPublicKey())

	opts := &server.Options{
		Host:             "127.0.0.1",
		Port:             -1,
		NoLog:            true,
		NoSigs:           true,
		JetStream:        true,
		StoreDir:         t.TempDir(),
		TrustedOperators: []*jwt.OperatorClaims{operatorClaims},
		SystemAccount:    sysKeys.AccountPublicKey,
		AccountResolver:  resolver,
	}
	srv, err := server.NewServer(opts)
	require.NoError(t, err)
	go srv.Start()
	require.True(t, srv.ReadyForConnections(10*time.Second), "nats-server did not start")
	t.Cleanup(func() { srv.Shutdown(); srv.WaitForShutdown() })

	return &natsEnv{t: t, srv: srv, signer: signer, keys: keys, spec: spec, admin: adminAuth(t, signer, keys)}
}

// adminAuth issues an unrestricted user in the Account, standing in for the
// convergence loop that creates Streams and Consumers.
func adminAuth(t *testing.T, signer *natsaccount.KeySigner, keys natsaccount.AccountKeys) nats.Option {
	t.Helper()
	kp, err := nkeys.CreateUser()
	require.NoError(t, err)
	pub, _ := kp.PublicKey()
	claims := jwt.NewUserClaims(pub)
	claims.IssuerAccount = keys.AccountPublicKey
	token, err := signer.SignUser(context.Background(), keys.SigningKeyRef, claims)
	require.NoError(t, err)
	seed, _ := kp.Seed()
	return nats.UserJWTAndSeed(token, string(seed))
}

// holder is a data-plane client key pair; only the public half is ever sent to
// the issuer.
type holder struct {
	pub  string
	seed string
}

func newHolder(t *testing.T) holder {
	t.Helper()
	kp, err := nkeys.CreateUser()
	require.NoError(t, err)
	pub, _ := kp.PublicKey()
	seed, _ := kp.Seed()
	return holder{pub: pub, seed: string(seed)}
}

func (e *natsEnv) issue(h holder, req natsaccount.UserRequest, now time.Time) nats.Option {
	e.t.Helper()
	req.AccountPublicKey = e.keys.AccountPublicKey
	req.SigningKeyRef = e.keys.SigningKeyRef
	req.UserPublicKey = h.pub
	cred, err := natsaccount.IssueUserJWT(context.Background(), e.signer, req, now)
	require.NoError(e.t, err)
	return holderOptions(cred.JWT, h)
}

// holderOptions authenticates as h and replies on h's own inbox, the contract
// a credential's subscribe permission enforces (SEC-014).
func holderOptions(jwt string, h holder) nats.Option {
	return func(o *nats.Options) error {
		if err := nats.UserJWTAndSeed(jwt, h.seed)(o); err != nil {
			return err
		}
		return nats.CustomInboxPrefix(natsaccount.InboxPrefix(h.pub))(o)
	}
}

type permissionErrors struct {
	mu   sync.Mutex
	errs []string
}

func (p *permissionErrors) record(_ *nats.Conn, _ *nats.Subscription, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.errs = append(p.errs, err.Error())
}

func (p *permissionErrors) violations() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, e := range p.errs {
		if strings.Contains(e, "Permissions Violation") {
			out = append(out, e)
		}
	}
	return out
}

func (e *natsEnv) connect(opts ...nats.Option) (*nats.Conn, *permissionErrors) {
	e.t.Helper()
	pe := &permissionErrors{}
	opts = append(opts, nats.ErrorHandler(pe.record), nats.Timeout(5*time.Second))
	nc, err := nats.Connect(e.srv.ClientURL(), opts...)
	require.NoError(e.t, err)
	e.t.Cleanup(nc.Close)
	return nc, pe
}

// provision creates the Streams "orders" (subject t.orders) and "audit", and
// the durable pull Consumers billing/other on "orders".
func (e *natsEnv) provision() {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	nc, _ := e.connect(e.admin)
	js, err := jetstream.New(nc)
	require.NoError(e.t, err)
	for _, topic := range []string{"orders", "audit"} {
		_, err = js.CreateStream(ctx, jetstream.StreamConfig{
			Name:     topic,
			Subjects: []string{natsaccount.StreamSubject(topic)},
			MaxBytes: 1 << 20,
			Storage:  jetstream.FileStorage,
		})
		require.NoError(e.t, err)
	}
	for _, sub := range []string{"billing", "other"} {
		_, err = js.CreateOrUpdateConsumer(ctx, "orders", jetstream.ConsumerConfig{
			Durable:   sub,
			AckPolicy: jetstream.AckExplicitPolicy,
		})
		require.NoError(e.t, err)
	}
}

func publisherOf(topic string) natsaccount.UserRequest {
	return natsaccount.UserRequest{Role: natsaccount.RolePublisher, Topic: topic}
}

func subscriberOf(topic, sub string) natsaccount.UserRequest {
	return natsaccount.UserRequest{Role: natsaccount.RoleSubscriber, Topic: topic, Subscription: sub}
}

func TestNATS_PublisherPublishesToItsTopicAndIsConfinedToIt(t *testing.T) {
	env := startNATS(t, nil)
	env.provision()
	nc, pe := env.connect(env.issue(newHolder(t), publisherOf("orders"), time.Now()))
	js, err := jetstream.New(nc)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	ack, err := js.Publish(ctx, "t.orders", []byte("hello"))

	require.NoError(t, err)
	require.Equal(t, "orders", ack.Stream)
	require.Equal(t, uint64(1), ack.Sequence)
	require.Empty(t, pe.violations())

	// 別Topicへのpublishは拒否される(ackが返らず、権限違反がサーバーから通知される)。
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer shortCancel()
	_, err = js.Publish(shortCtx, "t.audit", []byte("sneaky"))
	require.Error(t, err)
	require.Eventually(t, func() bool { return len(pe.violations()) > 0 }, 3*time.Second, 50*time.Millisecond)
	auditInfo := adminStreamInfo(t, env, "audit")
	require.Equal(t, uint64(0), auditInfo.State.Msgs, "the denied publish must not land in the other Stream")
}

func TestNATS_PublisherCannotReadManageOrConsume(t *testing.T) {
	env := startNATS(t, nil)
	env.provision()
	nc, pe := env.connect(env.issue(newHolder(t), publisherOf("orders"), time.Now()))

	_, subErr := nc.Subscribe("t.orders", func(*nats.Msg) {})
	require.NoError(t, subErr, "the client library accepts it; the server rejects it")
	_ = nc.Flush()
	require.Eventually(t, func() bool { return len(pe.violations()) > 0 }, 3*time.Second, 50*time.Millisecond, "subscribing to the data subject must be denied")

	for _, subject := range []string{
		"$JS.API.STREAM.DELETE.orders", "$JS.API.STREAM.PURGE.orders",
		"$JS.API.CONSUMER.DELETE.orders.billing", "$JS.API.CONSUMER.MSG.NEXT.orders.billing",
	} {
		_ = nc.Publish(subject, nil)
	}
	_ = nc.Flush()
	require.Eventually(t, func() bool { return len(pe.violations()) >= 5 }, 3*time.Second, 50*time.Millisecond)
	info := adminStreamInfo(t, env, "orders")
	require.NotNil(t, info, "the Stream must survive")
}

func TestNATS_SubscriberConsumesAndAcknowledgesItsSubscription(t *testing.T) {
	env := startNATS(t, nil)
	env.provision()
	pubNC, _ := env.connect(env.issue(newHolder(t), publisherOf("orders"), time.Now()))
	pubJS, err := jetstream.New(pubNC)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, body := range []string{"one", "two"} {
		_, err = pubJS.Publish(ctx, "t.orders", []byte(body))
		require.NoError(t, err)
	}

	subNC, pe := env.connect(env.issue(newHolder(t), subscriberOf("orders", "billing"), time.Now()))
	subJS, err := jetstream.New(subNC)
	require.NoError(t, err)
	cons, err := subJS.Consumer(ctx, "orders", "billing")
	require.NoError(t, err)
	batch, err := cons.Fetch(2, jetstream.FetchMaxWait(3*time.Second))
	require.NoError(t, err)
	var got []string
	for msg := range batch.Messages() {
		got = append(got, string(msg.Data()))
		require.NoError(t, msg.DoubleAck(ctx), "the ack subject must be permitted and confirmed by the server")
	}
	require.NoError(t, batch.Error())

	require.Equal(t, []string{"one", "two"}, got)
	require.Empty(t, pe.violations())
	info, err := adminConsumerInfo(t, env, "orders", "billing")
	require.NoError(t, err)
	require.Equal(t, uint64(2), info.AckFloor.Stream, "both messages acknowledged")
	require.Equal(t, 0, info.NumAckPending)
}

func TestNATS_SubscriberWorksWithTheLegacyPullSubscribeAPI(t *testing.T) {
	env := startNATS(t, nil)
	env.provision()
	pubNC, _ := env.connect(env.issue(newHolder(t), publisherOf("orders"), time.Now()))
	_, err := mustJS(t, pubNC).Publish("t.orders", []byte("legacy"))
	require.NoError(t, err)

	subNC, pe := env.connect(env.issue(newHolder(t), subscriberOf("orders", "billing"), time.Now()))
	sub, err := mustJS(t, subNC).PullSubscribe("", "billing", nats.Bind("orders", "billing"))
	require.NoError(t, err)
	msgs, err := sub.Fetch(1, nats.MaxWait(3*time.Second))
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	require.NoError(t, msgs[0].AckSync())

	require.Empty(t, pe.violations())
}

func TestNATS_SubscriberCannotTouchOtherConsumersOrPublish(t *testing.T) {
	env := startNATS(t, nil)
	env.provision()
	nc, pe := env.connect(env.issue(newHolder(t), subscriberOf("orders", "billing"), time.Now()))
	js, err := jetstream.New(nc)
	require.NoError(t, err)

	// 同じStreamの別Consumer(other)は読めない。
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	_, err = js.Consumer(ctx, "orders", "other")
	require.Error(t, err)
	require.Eventually(t, func() bool { return len(pe.violations()) > 0 }, 3*time.Second, 50*time.Millisecond)

	// データの発行も、Consumer/Streamの削除もできない。
	before := len(pe.violations())
	for _, subject := range []string{"t.orders", "$JS.API.CONSUMER.DELETE.orders.billing", "$JS.API.STREAM.DELETE.orders"} {
		_ = nc.Publish(subject, []byte("x"))
	}
	_ = nc.Flush()
	require.Eventually(t, func() bool { return len(pe.violations()) >= before+3 }, 3*time.Second, 50*time.Millisecond)
	require.Equal(t, uint64(0), adminStreamInfo(t, env, "orders").State.Msgs)
	_, err = adminConsumerInfo(t, env, "orders", "billing")
	require.NoError(t, err, "the Consumer must survive")
}

func TestNATS_ExpiredCredentialIsRejected(t *testing.T) {
	env := startNATS(t, nil)
	issuedLongAgo := time.Now().Add(-3 * time.Hour)

	opts := []nats.Option{env.issue(newHolder(t), publisherOf("orders"), issuedLongAgo), nats.Timeout(3 * time.Second)}
	_, err := nats.Connect(env.srv.ClientURL(), opts...)

	require.Error(t, err)
}

func TestNATS_ValidCredentialIsAcceptedWithAFutureExpiry(t *testing.T) {
	env := startNATS(t, nil)

	nc, _ := env.connect(env.issue(newHolder(t), publisherOf("orders"), time.Now()))

	require.True(t, nc.IsConnected())
}

func TestNATS_RevokedKeyIsRejectedWhileOthersAreNot(t *testing.T) {
	revokedHolder := newHolder(t)
	env := startNATS(t, map[string]time.Time{revokedHolder.pub: time.Now().Add(time.Minute)})

	_, err := nats.Connect(env.srv.ClientURL(), env.issue(revokedHolder, publisherOf("orders"), time.Now()), nats.Timeout(3*time.Second))
	require.Error(t, err, "a revoked key must not connect")

	nc, _ := env.connect(env.issue(newHolder(t), publisherOf("orders"), time.Now()))
	require.True(t, nc.IsConnected())
}

func TestNATS_CredentialCannotListenOnAnotherHoldersInbox(t *testing.T) {
	env := startNATS(t, nil)
	victim, spy := newHolder(t), newHolder(t)
	_, _ = env.connect(env.issue(victim, subscriberOf("orders", "billing"), time.Now()))
	nc, pe := env.connect(env.issue(spy, subscriberOf("orders", "billing"), time.Now()))

	// The spy's own inbox is allowed; the victim's and the shared default are not.
	_, err := nc.SubscribeSync(natsaccount.InboxPrefix(spy.pub) + ".>")
	require.NoError(t, err)
	require.NoError(t, nc.Flush())
	require.Empty(t, pe.violations())

	for _, subject := range []string{natsaccount.InboxPrefix(victim.pub) + ".>", "_INBOX.>"} {
		_, err = nc.SubscribeSync(subject)
		require.NoError(t, err)
		require.NoError(t, nc.Flush())
	}
	require.Eventually(t, func() bool { return len(pe.violations()) >= 2 }, 3*time.Second, 50*time.Millisecond)
}

func TestNATS_CredentialRequiresTheMatchingPrivateKey(t *testing.T) {
	env := startNATS(t, nil)
	owner := newHolder(t)
	thief := newHolder(t)
	// ownerのJWTにthiefの鍵でnonceへ署名して接続しようとする。
	token := extractJWT(t, env.issue(owner, publisherOf("orders"), time.Now()))

	_, err := nats.Connect(env.srv.ClientURL(), nats.UserJWTAndSeed(token, thief.seed), nats.Timeout(3*time.Second))

	require.Error(t, err, "a stolen JWT is useless without the NKey private key")
}

func TestNATS_JetStreamRefusesAStreamWithoutMaxBytes(t *testing.T) {
	env := startNATS(t, nil)
	nc, _ := env.connect(env.admin)
	js, err := jetstream.New(nc)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err = js.CreateStream(ctx, jetstream.StreamConfig{Name: "nolimit", Subjects: []string{"t.nolimit"}, Storage: jetstream.FileStorage})

	require.Error(t, err, "the Account JWT sets max_bytes_required")
}

func mustJS(t *testing.T, nc *nats.Conn) nats.JetStreamContext {
	t.Helper()
	js, err := nc.JetStream()
	require.NoError(t, err)
	return js
}

func adminStreamInfo(t *testing.T, env *natsEnv, stream string) *jetstream.StreamInfo {
	t.Helper()
	nc, _ := env.connect(env.admin)
	js, err := jetstream.New(nc)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := js.Stream(ctx, stream)
	require.NoError(t, err)
	info, err := s.Info(ctx)
	require.NoError(t, err)
	return info
}

func adminConsumerInfo(t *testing.T, env *natsEnv, stream, consumer string) (*jetstream.ConsumerInfo, error) {
	t.Helper()
	nc, _ := env.connect(env.admin)
	js, err := jetstream.New(nc)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := js.Consumer(ctx, stream, consumer)
	if err != nil {
		return nil, err
	}
	return c.Info(ctx)
}

// extractJWT reads the JWT back out of a UserJWTAndSeed option by applying it
// to throwaway options and invoking its callback.
func extractJWT(t *testing.T, opt nats.Option) string {
	t.Helper()
	var o nats.Options
	require.NoError(t, opt(&o))
	require.NotNil(t, o.UserJWT)
	token, err := o.UserJWT()
	require.NoError(t, err)
	return token
}
