package pubsub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/nats-io/nkeys"
	"golang.org/x/sync/singleflight"

	"github.com/lon9/minerva/pkg/natsaccount"
)

const (
	// claimsUpdateSubject is the full account resolver's endpoint for storing an
	// Account JWT; only a user of the system account may use it.
	claimsUpdateSubject = "$SYS.REQ.CLAIMS.UPDATE"
	// claimsDeleteSubject deletes Accounts from the resolver. It needs the
	// resolver's allow_delete and an operator-signed request.
	claimsDeleteSubject = "$SYS.REQ.CLAIMS.DELETE"

	// DefaultStreamReplicas is the Stream replication of the 3-node Tenant cluster.
	DefaultStreamReplicas = 3
	// duplicateWindow is how long Nats-Msg-Id deduplication remembers ids.
	duplicateWindow = 2 * time.Minute

	// adminUserTTL bounds an admin connection's credential. The backend reuses a
	// connection for half of it, then opens a fresh one.
	adminUserTTL = 10 * time.Minute

	requestTimeout = 10 * time.Second
)

// NATSBackendConfig configures NATSBackend.
type NATSBackendConfig struct {
	URL    string
	Signer natsaccount.Signer
	// SystemAuth authenticates a user of the system account, which pushes
	// Account JWTs.
	SystemAuth nats.Option
	// Options are extra connection options (TLS, timeouts).
	Options []nats.Option
	// Replicas is the Stream replica count; zero means 3.
	Replicas int
}

// NATSBackend is the Backend over a real NATS cluster in operator mode with the
// full account resolver. Stream and Consumer calls run as a short-lived admin
// user of the Project's Account, signed with its signing key.
type NATSBackend struct {
	cfg NATSBackendConfig

	// dials keeps one dial in flight per connection; mu guards only the fields below.
	dials singleflight.Group

	mu       sync.Mutex
	closed   bool
	sys      *nats.Conn
	accounts map[string]*adminConn
}

type adminConn struct {
	conn    *nats.Conn
	js      jetstream.JetStream
	expires time.Time
}

var _ Backend = (*NATSBackend)(nil)

// NewNATSBackend returns a NATSBackend. Connections are opened lazily.
func NewNATSBackend(cfg NATSBackendConfig) *NATSBackend {
	if cfg.Replicas == 0 {
		cfg.Replicas = DefaultStreamReplicas
	}
	return &NATSBackend{cfg: cfg, accounts: map[string]*adminConn{}}
}

// Replicas is the Stream replica count in effect.
func (b *NATSBackend) Replicas() int { return b.cfg.Replicas }

// Close drops every cached connection.
func (b *NATSBackend) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	if b.sys != nil {
		b.sys.Close()
		b.sys = nil
	}
	for k, c := range b.accounts {
		c.conn.Close()
		delete(b.accounts, k)
	}
}

// ConnectAsAccountAdmin opens a connection as a fresh, short-lived, unrestricted
// user of the Account. The user key pair exists only in this process.
func ConnectAsAccountAdmin(ctx context.Context, cfg NATSBackendConfig, acct AccountRef) (*nats.Conn, error) {
	kp, err := nkeys.CreateUser()
	if err != nil {
		return nil, fmt.Errorf("pubsub: create admin user key: %w", err)
	}
	pub, err := kp.PublicKey()
	if err != nil {
		return nil, fmt.Errorf("pubsub: admin user public key: %w", err)
	}
	seed, err := kp.Seed()
	if err != nil {
		return nil, fmt.Errorf("pubsub: admin user seed: %w", err)
	}
	claims := jwt.NewUserClaims(pub)
	claims.Name = "pubsub-admin"
	claims.IssuerAccount = acct.PublicKey
	claims.Expires = time.Now().Add(adminUserTTL).Unix()
	token, err := cfg.Signer.SignUser(ctx, acct.SigningKeyRef, claims)
	if err != nil {
		return nil, fmt.Errorf("pubsub: sign admin user: %w", err)
	}
	opts := append([]nats.Option{nats.UserJWTAndSeed(token, string(seed)), nats.Timeout(requestTimeout)}, cfg.Options...)
	conn, err := nats.Connect(cfg.URL, opts...)
	if err != nil {
		return nil, fmt.Errorf("pubsub: connect to account: %w", err)
	}
	return conn, nil
}

// PushAccountJWT implements Backend.
func (b *NATSBackend) PushAccountJWT(ctx context.Context, accountPublicKey, accountJWT string) error {
	conn, err := b.systemConn(ctx)
	if err != nil {
		return err
	}
	return resolverRequest(ctx, conn, claimsUpdateSubject, accountJWT, "push account "+accountPublicKey)
}

// DeleteAccount implements Backend. The resolver must run with allow_delete.
func (b *NATSBackend) DeleteAccount(ctx context.Context, accountPublicKey string) error {
	request, err := b.cfg.Signer.SignDeleteRequest(ctx, []string{accountPublicKey})
	if err != nil {
		return fmt.Errorf("pubsub: delete account %s: %w", accountPublicKey, err)
	}
	conn, err := b.systemConn(ctx)
	if err != nil {
		return err
	}
	if err := resolverRequest(ctx, conn, claimsDeleteSubject, request, "delete account "+accountPublicKey); err != nil {
		return err
	}
	b.dropAccountConn(accountPublicKey)
	return nil
}

// dropAccountConn closes the cached admin connection of an Account that no
// longer exists.
func (b *NATSBackend) dropAccountConn(accountPublicKey string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if c, ok := b.accounts[accountPublicKey]; ok {
		c.conn.Close()
		delete(b.accounts, accountPublicKey)
	}
}

// resolverRequest sends one request to the system account's resolver endpoint
// and turns its JSON error response into a Go error. what labels the error.
func resolverRequest(ctx context.Context, conn *nats.Conn, subject, payload, what string) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	msg, err := conn.RequestWithContext(ctx, subject, []byte(payload))
	if err != nil {
		return fmt.Errorf("pubsub: %s: %w", what, err)
	}
	var resp struct {
		Error *struct {
			Code        int    `json:"code"`
			Description string `json:"description"`
		} `json:"error"`
	}
	if err := json.Unmarshal(msg.Data, &resp); err != nil {
		return fmt.Errorf("pubsub: %s: unreadable response: %w", what, err)
	}
	if resp.Error != nil {
		return fmt.Errorf("pubsub: %s: %d %s", what, resp.Error.Code, resp.Error.Description)
	}
	return nil
}

// EnsureStream implements Backend.
func (b *NATSBackend) EnsureStream(ctx context.Context, acct AccountRef, spec StreamSpec) (bool, error) {
	if err := natsaccount.ValidateName(spec.Name); err != nil {
		return false, err
	}
	if spec.MaxMsgSize > math.MaxInt32 {
		return false, fmt.Errorf("pubsub: max message size %d exceeds %d", spec.MaxMsgSize, math.MaxInt32)
	}
	js, err := b.jetstreamFor(ctx, acct)
	if err != nil {
		return false, err
	}
	want := jetstream.StreamConfig{
		Name:       spec.Name,
		Subjects:   []string{natsaccount.StreamSubject(spec.Name)},
		Retention:  jetstream.LimitsPolicy,
		Storage:    jetstream.FileStorage,
		Discard:    jetstream.DiscardOld,
		MaxAge:     spec.MaxAge,
		MaxBytes:   spec.MaxBytes,
		MaxMsgSize: int32(spec.MaxMsgSize),
		Duplicates: duplicateWindow,
		Replicas:   b.cfg.Replicas,
	}
	existing, err := js.Stream(ctx, spec.Name)
	switch {
	case err == nil:
		if streamMatches(existing.CachedInfo().Config, want) {
			return false, nil
		}
	case !errors.Is(err, jetstream.ErrStreamNotFound):
		return false, fmt.Errorf("pubsub: get stream %s: %w", spec.Name, err)
	}
	if _, err := js.CreateOrUpdateStream(ctx, want); err != nil {
		return false, fmt.Errorf("pubsub: ensure stream %s: %w", spec.Name, err)
	}
	return true, nil
}

// streamMatches compares the fields the service manages; the server fills in
// the rest.
func streamMatches(have, want jetstream.StreamConfig) bool {
	return slices.Equal(have.Subjects, want.Subjects) &&
		have.Retention == want.Retention &&
		have.Storage == want.Storage &&
		have.Discard == want.Discard &&
		have.MaxAge == want.MaxAge &&
		have.MaxBytes == want.MaxBytes &&
		have.MaxMsgSize == want.MaxMsgSize &&
		have.Duplicates == want.Duplicates &&
		have.Replicas == want.Replicas
}

// DeleteStream implements Backend.
func (b *NATSBackend) DeleteStream(ctx context.Context, acct AccountRef, name string) error {
	js, err := b.jetstreamFor(ctx, acct)
	if err != nil {
		return err
	}
	if err := js.DeleteStream(ctx, name); err != nil && !errors.Is(err, jetstream.ErrStreamNotFound) {
		return fmt.Errorf("pubsub: delete stream %s: %w", name, err)
	}
	return nil
}

// EnsureConsumer implements Backend.
func (b *NATSBackend) EnsureConsumer(ctx context.Context, acct AccountRef, spec ConsumerSpec) (bool, error) {
	if err := natsaccount.ValidateName(spec.Stream); err != nil {
		return false, err
	}
	if err := natsaccount.ValidateName(spec.Name); err != nil {
		return false, err
	}
	js, err := b.jetstreamFor(ctx, acct)
	if err != nil {
		return false, err
	}
	deliver := jetstream.DeliverAllPolicy
	if spec.DeliverNew {
		deliver = jetstream.DeliverNewPolicy
	}
	want := jetstream.ConsumerConfig{
		Durable:       spec.Name,
		AckPolicy:     jetstream.AckExplicitPolicy,
		DeliverPolicy: deliver,
		FilterSubject: natsaccount.StreamSubject(spec.Stream),
		AckWait:       spec.AckWait,
		MaxDeliver:    spec.MaxDeliver,
	}
	existing, err := js.Consumer(ctx, spec.Stream, spec.Name)
	switch {
	case err == nil:
		if consumerMatches(existing.CachedInfo().Config, want) {
			return false, nil
		}
	case !errors.Is(err, jetstream.ErrConsumerNotFound) && !errors.Is(err, jetstream.ErrStreamNotFound):
		return false, fmt.Errorf("pubsub: get consumer %s/%s: %w", spec.Stream, spec.Name, err)
	}
	if _, err := js.CreateOrUpdateConsumer(ctx, spec.Stream, want); err != nil {
		return false, fmt.Errorf("pubsub: ensure consumer %s/%s: %w", spec.Stream, spec.Name, err)
	}
	return true, nil
}

// consumerMatches compares the fields the service manages; the server fills in
// the rest.
func consumerMatches(have, want jetstream.ConsumerConfig) bool {
	return have.AckPolicy == want.AckPolicy &&
		have.DeliverPolicy == want.DeliverPolicy &&
		have.FilterSubject == want.FilterSubject &&
		have.AckWait == want.AckWait &&
		have.MaxDeliver == want.MaxDeliver
}

// DeleteConsumer implements Backend.
func (b *NATSBackend) DeleteConsumer(ctx context.Context, acct AccountRef, stream, name string) error {
	js, err := b.jetstreamFor(ctx, acct)
	if err != nil {
		return err
	}
	err = js.DeleteConsumer(ctx, stream, name)
	if err != nil && !errors.Is(err, jetstream.ErrConsumerNotFound) && !errors.Is(err, jetstream.ErrStreamNotFound) {
		return fmt.Errorf("pubsub: delete consumer %s/%s: %w", stream, name, err)
	}
	return nil
}
