package asyncbatch

import (
	"fmt"
	"strings"
	"testing"
)

// testEvent is a minimal event shape for exercising queue[E] directly: id
// tracks identity, priority stands in for auditlog's isPriority(Outcome), and
// payload lets a test grow approxSize.
type testEvent struct {
	id       string
	priority bool
	payload  string
}

const testEventOverhead = 8

func testApproxSize(e testEvent) int  { return testEventOverhead + len(e.payload) }
func testIsPriority(e testEvent) bool { return e.priority }

func tev(id string) testEvent  { return testEvent{id: id} }
func tevp(id string) testEvent { return testEvent{id: id, priority: true} }
func newTestQueue(capacity int) *queue[testEvent] {
	return newQueue[testEvent](capacity, testIsPriority, testApproxSize, false)
}

// newFIFOQueue disables the priority lane entirely, matching platformevents'
// plain-FIFO shape.
func newFIFOQueue(capacity int) *queue[testEvent] {
	return newQueue[testEvent](capacity, func(testEvent) bool { return false }, testApproxSize, true)
}

func testIDs(events []testEvent) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.id
	}
	return out
}

func assertTestIDs(t *testing.T, got []testEvent, want ...string) {
	t.Helper()
	if fmt.Sprint(testIDs(got)) != fmt.Sprint(want) {
		t.Fatalf("ids = %v, want %v", testIDs(got), want)
	}
}

// --- priority-lane behavior (auditlog's shape) ---

func TestQueueKeepsEveryEventUpToCapacity(t *testing.T) {
	q := newTestQueue(3)

	d1 := q.push(tev("1"))
	d2 := q.push(tevp("2"))
	d3 := q.push(tevp("3"))

	if d1 != nil || d2 != nil || d3 != nil {
		t.Fatalf("nothing should be dropped below capacity, got %v %v %v", d1, d2, d3)
	}
	if q.len() != 3 {
		t.Fatalf("len = %d, want 3", q.len())
	}
}

func TestQueuePopReturnsEventsInArrivalOrderAcrossLanes(t *testing.T) {
	q := newTestQueue(10)
	q.push(tev("1"))
	q.push(tevp("2"))
	q.push(tev("3"))
	q.push(tevp("4"))

	got := q.pop(3)

	assertTestIDs(t, got, "1", "2", "3")
	if q.len() != 1 {
		t.Fatalf("len after pop = %d, want 1", q.len())
	}
	assertTestIDs(t, q.pop(10), "4")
}

func TestQueuePopOnEmptyReturnsNothing(t *testing.T) {
	q := newTestQueue(2)

	if got := q.pop(5); len(got) != 0 {
		t.Fatalf("pop on empty = %v, want nothing", testIDs(got))
	}
}

func TestQueueDropsIncomingSheddableWhenFull(t *testing.T) {
	q := newTestQueue(2)
	q.push(tev("1"))
	q.push(tevp("2"))

	dropped := q.push(tev("3"))

	if dropped == nil || dropped.id != "3" {
		t.Fatalf("dropped = %v, want the incoming sheddable 3", dropped)
	}
	assertTestIDs(t, q.pop(10), "1", "2")
}

func TestQueueEvictsOldestSheddableToKeepIncomingPriority(t *testing.T) {
	q := newTestQueue(3)
	q.push(tev("1"))
	q.push(tevp("2"))
	q.push(tev("3"))

	dropped := q.push(tevp("4"))

	if dropped == nil || dropped.id != "1" || dropped.priority {
		t.Fatalf("dropped = %v, want the oldest sheddable 1", dropped)
	}
	assertTestIDs(t, q.pop(10), "2", "3", "4")
}

func TestQueueDropsIncomingPriorityWhenFullOfPriority(t *testing.T) {
	q := newTestQueue(2)
	q.push(tevp("1"))
	q.push(tevp("2"))

	dropped := q.push(tevp("3"))

	if dropped == nil || dropped.id != "3" {
		t.Fatalf("dropped = %v, want the incoming priority 3", dropped)
	}
	assertTestIDs(t, q.pop(10), "1", "2")
}

func TestQueueFloodOfPriorityDisplacesEverySheddableThenDropsNewcomers(t *testing.T) {
	const capacity = 100
	q := newTestQueue(capacity)
	for i := range capacity {
		q.push(tev(fmt.Sprintf("s%d", i)))
	}

	var droppedSheddable, droppedPriority int
	for i := range 2 * capacity {
		d := q.push(tevp(fmt.Sprintf("p%d", i)))
		switch {
		case d == nil:
		case !d.priority:
			droppedSheddable++
		default:
			droppedPriority++
		}
	}

	if droppedSheddable != capacity {
		t.Errorf("dropped sheddable = %d, want %d", droppedSheddable, capacity)
	}
	if droppedPriority != capacity {
		t.Errorf("dropped priority = %d, want %d (the newcomers once only priority remain)", droppedPriority, capacity)
	}
	got := q.pop(capacity + 1)
	if len(got) != capacity {
		t.Fatalf("kept %d events, want %d", len(got), capacity)
	}
	for _, e := range got {
		if !e.priority {
			t.Fatalf("kept a non-priority event %s; only priority should remain", e.id)
		}
	}
}

func TestQueueFreesRoomAfterPop(t *testing.T) {
	q := newTestQueue(1)
	q.push(tevp("1"))
	q.pop(1)

	dropped := q.push(tev("2"))

	if dropped != nil {
		t.Fatalf("dropped = %v, want none after room was freed", dropped)
	}
	assertTestIDs(t, q.pop(10), "2")
}

func TestQueuePopBytesStopsBeforeTheByteBudgetButAlwaysTakesOneEvent(t *testing.T) {
	big := func(id string) testEvent { return testEvent{id: id, payload: strings.Repeat("x", 1000)} }
	q := newTestQueue(10)
	for _, id := range []string{"1", "2", "3", "4"} {
		q.push(big(id))
	}
	budget := 2*testApproxSize(big("x")) + 10

	first, _ := q.popBytes(10, budget)
	second, _ := q.popBytes(10, 1) // a budget smaller than any event still yields one

	assertTestIDs(t, first, "1", "2")
	assertTestIDs(t, second, "3")
	assertTestIDs(t, q.pop(10), "4")
}

func TestQueuePopBytesReportsTheSequenceOfTheFirstEventAndTheQueueTracksTheOldest(t *testing.T) {
	q := newTestQueue(10)
	q.push(tev("1"))  // seq 0
	q.push(tevp("2")) // seq 1
	q.push(tev("3"))  // seq 2
	if seq, ok := q.oldestSeq(); !ok || seq != 0 {
		t.Fatalf("oldestSeq = %d, %v; want 0, true", seq, ok)
	}

	_, first := q.popBytes(2, 1<<20)

	if first != 0 {
		t.Errorf("first seq = %d, want 0", first)
	}
	if seq, ok := q.oldestSeq(); !ok || seq != 2 {
		t.Errorf("oldestSeq after pop = %d, %v; want 2, true", seq, ok)
	}
	q.pop(1)
	if _, ok := q.oldestSeq(); ok {
		t.Error("oldestSeq on an empty queue must report false")
	}
	if q.nextSeq != 3 {
		t.Errorf("nextSeq = %d, want 3", q.nextSeq)
	}
}

// --- plain FIFO behavior (platformevents' shape: IsPriority always false) ---

func TestFIFOQueuePushPop(t *testing.T) {
	q := newFIFOQueue(10)
	q.push(tev("a"))
	q.push(tev("b"))
	q.push(tev("c"))

	if got := q.len(); got != 3 {
		t.Fatalf("len() = %d, want 3", got)
	}
	got := q.pop(2)
	if len(got) != 2 || got[0].id != "a" || got[1].id != "b" {
		t.Fatalf("pop(2) = %+v, want [a b]", got)
	}
	if got := q.len(); got != 1 {
		t.Fatalf("len() after pop = %d, want 1", got)
	}
}

func TestFIFOQueuePushDropsOldestWhenFull(t *testing.T) {
	q := newFIFOQueue(2)
	q.push(tev("a"))
	q.push(tev("b"))
	dropped := q.push(tev("c"))

	if dropped == nil || dropped.id != "a" {
		t.Fatalf("dropped = %v, want event a", dropped)
	}
	if got := q.len(); got != 2 {
		t.Fatalf("len() = %d, want 2 (capacity)", got)
	}
	got := q.pop(2)
	if len(got) != 2 || got[0].id != "b" || got[1].id != "c" {
		t.Fatalf("pop(2) after drop = %+v, want [b c]", got)
	}
}

func TestFIFOQueuePushWithinCapacityDropsNothing(t *testing.T) {
	q := newFIFOQueue(2)
	q.push(tev("a"))
	if dropped := q.push(tev("b")); dropped != nil {
		t.Fatalf("dropped = %v, want nil (queue not yet full)", dropped)
	}
}

func TestFIFOQueueOldestSeqEmptyQueue(t *testing.T) {
	q := newFIFOQueue(10)
	if _, ok := q.oldestSeq(); ok {
		t.Fatal("oldestSeq() ok = true for an empty queue, want false")
	}
}

func TestFIFOQueuePopBytesAlwaysTakesAtLeastOneEvent(t *testing.T) {
	q := newFIFOQueue(10)
	q.push(testEvent{id: "a", payload: "this payload alone exceeds the byte budget below"})
	q.push(tev("b"))

	events, first := q.popBytes(10, 1) // budget of 1 byte: still must take the first event
	if len(events) != 1 || events[0].id != "a" {
		t.Fatalf("popBytes = %+v, want [a] alone", events)
	}
	if first != 0 {
		t.Fatalf("firstSeq = %d, want 0", first)
	}
	if got := q.len(); got != 1 {
		t.Fatalf("len() = %d, want 1 (b left behind)", got)
	}
}

func TestFIFOQueuePopBytesStopsBeforeExceedingBudget(t *testing.T) {
	q := newFIFOQueue(10)
	q.push(tev("a"))
	q.push(tev("b"))
	q.push(tev("c"))

	small := testApproxSize(tev("x"))
	events, _ := q.popBytes(10, small*2) // room for two small events, not three
	if len(events) != 2 {
		t.Fatalf("popBytes returned %d events, want 2", len(events))
	}
}

func TestFIFOQueuePopEmptyReturnsNil(t *testing.T) {
	q := newFIFOQueue(10)
	if got := q.pop(5); len(got) != 0 {
		t.Fatalf("pop(5) on empty queue = %+v, want empty", got)
	}
}
