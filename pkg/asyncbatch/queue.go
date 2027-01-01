package asyncbatch

import "math"

// queue is the bounded buffer between Enqueue and the sender goroutine. When
// it is full, an event isPriority marks false (sheddable) is shed before one
// it marks true (priority): the queue overflows during an attack or an
// outage, exactly when a priority event is the one worth keeping. An incoming
// priority event evicts the oldest sheddable one to make room; an incoming
// sheddable event never evicts anything of its own accord and is simply
// refused once nothing sheddable is left, unless fifo is set (see below).
// Only when the queue holds nothing but priority events is a priority
// newcomer dropped.
//
// fifo relaxes that last rule: with it set, an incoming sheddable event may
// also evict the oldest sheddable one. Paired with an isPriority hook that
// always returns false (so every event is sheddable and the priority lane
// stays empty), that makes the queue a plain FIFO that always evicts the
// oldest event to make room — platformevents' shape, which has no priority
// concept at all.
//
// Events stay in arrival order across the two lanes, and shedding costs O(1),
// so a flood of priority events cannot make Enqueue slow.
//
// queue is not safe for concurrent use; Client guards it with its mutex.
type queue[E any] struct {
	capacity   int
	isPriority func(E) bool
	approxSize func(E) int
	fifo       bool
	// nextSeq numbers the next pushed event. Sequence numbers only grow, and
	// pops take the lowest first, so every event numbered below oldestSeq has
	// left the queue (sent, or shed).
	nextSeq uint64
	// sheddable and priority each hold their events in arrival order.
	sheddable []queued[E]
	priority  []queued[E]
}

type queued[E any] struct {
	seq   uint64
	event E
}

func newQueue[E any](capacity int, isPriority func(E) bool, approxSize func(E) int, fifo bool) *queue[E] {
	return &queue[E]{capacity: capacity, isPriority: isPriority, approxSize: approxSize, fifo: fifo}
}

func (q *queue[E]) len() int { return len(q.sheddable) + len(q.priority) }

// oldestSeq is the sequence number of the event at the head of the queue.
func (q *queue[E]) oldestSeq() (uint64, bool) {
	switch {
	case len(q.sheddable) == 0 && len(q.priority) == 0:
		return 0, false
	case len(q.priority) == 0:
		return q.sheddable[0].seq, true
	case len(q.sheddable) == 0:
		return q.priority[0].seq, true
	}
	return min(q.sheddable[0].seq, q.priority[0].seq), true
}

// push adds e. If that would exceed the capacity it returns the event that
// was shed to make the decision, which is e itself or the oldest sheddable
// event; otherwise it returns nil.
func (q *queue[E]) push(e E) (dropped *E) {
	if q.len() >= q.capacity {
		canEvict := len(q.sheddable) > 0 && (q.isPriority(e) || q.fifo)
		if !canEvict {
			return &e
		}
		evicted := q.sheddable[0].event
		q.sheddable[0] = queued[E]{}
		q.sheddable = q.sheddable[1:]
		dropped = &evicted
	}
	item := queued[E]{seq: q.nextSeq, event: e}
	q.nextSeq++
	if q.isPriority(e) {
		q.priority = append(q.priority, item)
	} else {
		q.sheddable = append(q.sheddable, item)
	}
	return dropped
}

// pop removes and returns up to n events, oldest first.
func (q *queue[E]) pop(n int) []E {
	events, _ := q.popBytes(n, math.MaxInt)
	return events
}

// popBytes removes and returns up to n events, oldest first, stopping before
// the events' estimated size would pass maxBytes. It always takes at least
// one event when the queue is not empty, so an event bigger than the budget
// still goes out (alone). It also returns the sequence number of the first
// event taken.
func (q *queue[E]) popBytes(n, maxBytes int) (events []E, firstSeq uint64) {
	events = make([]E, 0, min(n, q.len()))
	total := 0
	for len(events) < n {
		lane, ok := q.headLane()
		if !ok {
			break
		}
		head := (*lane)[0]
		size := q.approxSize(head.event)
		if len(events) > 0 && total+size > maxBytes {
			break
		}
		if len(events) == 0 {
			firstSeq = head.seq
		}
		total += size
		events = append(events, head.event)
		(*lane)[0] = queued[E]{}
		*lane = (*lane)[1:]
	}
	return events, firstSeq
}

// headLane is the lane holding the oldest event.
func (q *queue[E]) headLane() (*[]queued[E], bool) {
	switch {
	case len(q.sheddable) == 0 && len(q.priority) == 0:
		return nil, false
	case len(q.priority) == 0 || (len(q.sheddable) > 0 && q.sheddable[0].seq < q.priority[0].seq):
		return &q.sheddable, true
	}
	return &q.priority, true
}
