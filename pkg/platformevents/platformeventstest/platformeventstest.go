// Package platformeventstest holds test doubles for platformevents.Recorder shared by the
// services whose tests assert on the notification events a server records.
package platformeventstest

import (
	"context"
	"sync"

	"github.com/lon9/minerva/pkg/platformevents"
)

// Recorder collects what the server records, standing in for *platformevents.Client
// so a test can assert on events without a writer.
type Recorder struct {
	mu     sync.Mutex
	Events []platformevents.Event
}

var _ platformevents.Recorder = (*Recorder)(nil)

// Record appends e to Events.
func (r *Recorder) Record(_ context.Context, e platformevents.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Events = append(r.Events, e)
}
