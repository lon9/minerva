package eventbus_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/eventbus"
	"github.com/lon9/minerva/pkg/eventbus/natstest"
)

const testWait = 5 * time.Second

var projectState = eventbus.StreamSpec{
	Name:              "PROJECT_STATE",
	Subjects:          []string{"paas.project.state.>"},
	MaxMsgsPerSubject: 1,
	MaxBytes:          1 << 20,
}

type received struct {
	subject string
	data    string
}

// collector is a Handler that records deliveries and can fail the first n.
type collector struct {
	mu      sync.Mutex
	got     []received
	failing int
	ch      chan received
}

func newCollector(failFirst int) *collector {
	return &collector{failing: failFirst, ch: make(chan received, 64)}
}

func (c *collector) handle(_ context.Context, subject string, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := received{subject, string(data)}
	c.got = append(c.got, r)
	if c.failing > 0 {
		c.failing--
		return errors.New("transient failure")
	}
	c.ch <- r
	return nil
}

func (c *collector) calls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.got)
}

func (c *collector) next(t *testing.T) received {
	t.Helper()
	select {
	case r := <-c.ch:
		return r
	case <-time.After(testWait):
		t.Fatal("timed out waiting for a delivery")
		return received{}
	}
}

func (c *collector) expectNone(t *testing.T) {
	t.Helper()
	select {
	case r := <-c.ch:
		t.Fatalf("unexpected delivery %+v", r)
	case <-time.After(300 * time.Millisecond):
	}
}

func newBus(t *testing.T, opts ...eventbus.Option) *eventbus.Bus {
	t.Helper()
	bus, err := eventbus.Connect(natstest.NewServer(t), opts...)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(bus.Close)
	if err := bus.EnsureStream(context.Background(), projectState); err != nil {
		t.Fatalf("EnsureStream: %v", err)
	}
	return bus
}

func TestBus_DeliversAPublishedMessageWithItsSubjectAndAcksIt(t *testing.T) {
	// Arrange
	ctx := context.Background()
	bus := newBus(t)
	c := newCollector(0)
	stop, err := bus.Subscribe(ctx, "PROJECT_STATE", "test-consumer", "paas.project.state.>", c.handle)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer stop()

	// Act
	if err := bus.Publish(ctx, "paas.project.state.p1", "id-1", []byte("DELETE_REQUESTED")); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	// Assert
	if got := c.next(t); got != (received{"paas.project.state.p1", "DELETE_REQUESTED"}) {
		t.Fatalf("got %+v", got)
	}
	c.expectNone(t) // acked: not redelivered
}

func TestBus_RedeliversAMessageWhoseHandlerFailed(t *testing.T) {
	// Arrange: the handler fails twice, then succeeds.
	ctx := context.Background()
	bus := newBus(t, eventbus.WithRetryDelay(20*time.Millisecond))
	c := newCollector(2)
	stop, _ := bus.Subscribe(ctx, "PROJECT_STATE", "retrying", "paas.project.state.>", c.handle)
	defer stop()

	// Act
	_ = bus.Publish(ctx, "paas.project.state.p1", "id-1", []byte("v1"))

	// Assert
	if got := c.next(t); got.data != "v1" {
		t.Fatalf("got %+v", got)
	}
	if n := c.calls(); n != 3 {
		t.Fatalf("handler ran %d times, want 3 (2 failures then success)", n)
	}
}

func TestBus_ANewSubscriberReplaysOnlyTheLatestMessagePerSubject(t *testing.T) {
	// Arrange: ADR-0090 Decision 2 - the stream is a last-value snapshot.
	ctx := context.Background()
	bus := newBus(t)
	for i, state := range []string{"ACTIVE", "DELETE_REQUESTED", "DELETING"} {
		if err := bus.Publish(ctx, "paas.project.state.p1", "p1-"+string(rune('a'+i)), []byte(state)); err != nil {
			t.Fatalf("Publish: %v", err)
		}
	}
	_ = bus.Publish(ctx, "paas.project.state.p2", "p2-a", []byte("ACTIVE"))

	// Act
	c := newCollector(0)
	stop, _ := bus.Subscribe(ctx, "PROJECT_STATE", "late-joiner", "paas.project.state.>", c.handle)
	defer stop()

	// Assert: one message per project - the latest.
	seen := map[string]string{}
	for range 2 {
		r := c.next(t)
		seen[r.subject] = r.data
	}
	if seen["paas.project.state.p1"] != "DELETING" || seen["paas.project.state.p2"] != "ACTIVE" {
		t.Fatalf("replayed %v, want p1=DELETING p2=ACTIVE", seen)
	}
	c.expectNone(t)
}

func TestBus_PublishWithTheSameMessageIDIsDeduplicated(t *testing.T) {
	// Arrange: a stream that keeps every message, so only dedup can collapse them.
	ctx := context.Background()
	bus := newBus(t)
	if err := bus.EnsureStream(ctx, eventbus.StreamSpec{Name: "EVENTS", Subjects: []string{"paas.events.>"}, MaxBytes: 1 << 20}); err != nil {
		t.Fatalf("EnsureStream: %v", err)
	}
	c := newCollector(0)
	stop, _ := bus.Subscribe(ctx, "EVENTS", "dedupe", "paas.events.>", c.handle)
	defer stop()

	// Act: an outbox relay retrying the same row publishes it twice.
	_ = bus.Publish(ctx, "paas.events.x", "outbox-42", []byte("once"))
	_ = bus.Publish(ctx, "paas.events.x", "outbox-42", []byte("once"))

	// Assert
	c.next(t)
	c.expectNone(t)
}

func TestBus_PublishFailsWhenNoStreamCoversTheSubject(t *testing.T) {
	bus := newBus(t)

	err := bus.Publish(context.Background(), "paas.unknown.thing", "id", []byte("x"))

	if err == nil {
		t.Fatal("Publish succeeded without a stream; a missing PubAck must be an error (ADR-0045 Decision 2)")
	}
}

func TestBus_EnsureStreamIsIdempotent(t *testing.T) {
	bus := newBus(t)

	if err := bus.EnsureStream(context.Background(), projectState); err != nil {
		t.Fatalf("second EnsureStream: %v", err)
	}
}

func TestBus_ADurableConsumerResumesWhereItLeftOff(t *testing.T) {
	// Arrange
	ctx := context.Background()
	bus := newBus(t)
	if err := bus.EnsureStream(ctx, eventbus.StreamSpec{Name: "EVENTS", Subjects: []string{"paas.events.>"}, MaxBytes: 1 << 20}); err != nil {
		t.Fatalf("EnsureStream: %v", err)
	}
	first := newCollector(0)
	stop, _ := bus.Subscribe(ctx, "EVENTS", "resumable", "paas.events.>", first.handle)
	_ = bus.Publish(ctx, "paas.events.a", "m1", []byte("one"))
	first.next(t)
	stop()

	// Act: publish while nobody is subscribed, then resubscribe under the same durable name.
	_ = bus.Publish(ctx, "paas.events.a", "m2", []byte("two"))
	second := newCollector(0)
	stop2, _ := bus.Subscribe(ctx, "EVENTS", "resumable", "paas.events.>", second.handle)
	defer stop2()

	// Assert: only the message missed while away.
	if got := second.next(t); got.data != "two" {
		t.Fatalf("got %+v, want only 'two'", got)
	}
	second.expectNone(t)
}

func TestConnect_FailsForAnUnreachableServer(t *testing.T) {
	if _, err := eventbus.Connect("nats://127.0.0.1:1"); err == nil {
		t.Fatal("Connect succeeded against a closed port")
	}
}

func TestBus_EnsureStreamRejectsAStreamWithoutARetentionLimit(t *testing.T) {
	// ADR-0045 Decision 2: an unbounded stream can fill the disk and stop the server.
	bus := newBus(t)

	err := bus.EnsureStream(context.Background(), eventbus.StreamSpec{Name: "UNBOUNDED", Subjects: []string{"paas.unbounded.>"}})

	if err == nil {
		t.Fatal("EnsureStream accepted a stream with no MaxBytes")
	}
}

func TestBus_SubscribeFailsForAMissingStream(t *testing.T) {
	bus := newBus(t)

	_, err := bus.Subscribe(context.Background(), "NO_SUCH_STREAM", "c", "x.>", newCollector(0).handle)

	if err == nil {
		t.Fatal("Subscribe succeeded for a stream that does not exist")
	}
}
