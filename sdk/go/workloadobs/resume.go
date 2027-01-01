package workloadobs

import (
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	workloadobsv1 "github.com/lon9/minerva/proto/paas/workloadobs/v1"
)

const (
	// resumeOverlap is how far behind the newest line a follow that was cut reads again, for a
	// line written earlier and ingested later. It is the server's own lag window.
	resumeOverlap = 30 * time.Second
	// prunePoint is the least number of remembered entries worth pruning.
	prunePoint = 1024
)

type entryKey struct {
	at                      int64
	pod, container, message string
}

func keyOf(e *workloadobsv1.LogEntry) entryKey {
	return entryKey{at: e.GetTime().AsTime().UnixNano(), pod: e.GetPod(), container: e.GetContainer(), message: e.GetMessage()}
}

// recentEntries remembers what a follow received within resumeOverlap of its newest line: the
// next stream reads from there and gets those once more.
type recentEntries struct {
	first, newest time.Time
	keys          []entryKey
	pruneAt       int
}

func (r *recentEntries) add(e *workloadobsv1.LogEntry) {
	if e.GetTime() == nil {
		return
	}
	at := e.GetTime().AsTime()
	if r.first.IsZero() {
		r.first = at
	}
	if at.After(r.newest) {
		r.newest = at
	}
	r.keys = append(r.keys, keyOf(e))
	if len(r.keys) >= max(r.pruneAt, prunePoint) {
		r.prune()
		r.pruneAt = 2 * len(r.keys)
	}
}

// from is where the next stream starts: not behind the first line received, so a first read cut
// at its limit does not get older lines later.
func (r *recentEntries) from() time.Time {
	from := r.newest.Add(-resumeOverlap)
	if from.Before(r.first) {
		return r.first
	}
	return from
}

func (r *recentEntries) prune() {
	from := r.from().UnixNano()
	kept := make([]entryKey, 0, len(r.keys))
	for _, k := range r.keys {
		if k.at >= from {
			kept = append(kept, k)
		}
	}
	r.keys = kept
}

// start is the start of the next stream, or nil when nothing has been received.
func (r *recentEntries) start() *timestamppb.Timestamp {
	if r.first.IsZero() {
		return nil
	}
	return timestamppb.New(r.from())
}

// replayed returns what the next stream is expected to repeat.
func (r *recentEntries) replayed() repeats {
	if !r.first.IsZero() {
		r.prune()
	}
	count := repeats{}
	for _, k := range r.keys {
		count[k]++
	}
	return count
}

type repeats map[entryKey]int

// take reports whether e was already received, counting it off.
func (r repeats) take(e *workloadobsv1.LogEntry) bool {
	k := keyOf(e)
	if r[k] == 0 {
		return false
	}
	r[k]--
	return true
}
