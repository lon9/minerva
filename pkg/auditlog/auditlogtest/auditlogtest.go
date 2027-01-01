// Package auditlogtest holds test doubles for auditlog.Recorder shared by the
// services whose tests assert on the audit events a server records.
package auditlogtest

import (
	"context"
	"sync"

	"github.com/lon9/minerva/pkg/auditlog"
)

// Recorder collects what the server records, standing in for *auditlog.Client
// so a test can assert on events without a writer.
type Recorder struct {
	mu     sync.Mutex
	Events []auditlog.Event
}

var _ auditlog.Recorder = (*Recorder)(nil)

// Record appends e to Events.
func (r *Recorder) Record(_ context.Context, e auditlog.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Events = append(r.Events, e)
}
