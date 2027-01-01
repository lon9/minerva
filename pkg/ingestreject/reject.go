// Package ingestreject implements the "one event failed validation" outcome
// shared by the control plane's ingest validators (services/audit,
// services/notification): a *Rejection labels why an event was rejected, for
// the rejection metric and the log line. It is reported per event as
// EVENT_STATUS_REJECTED_VALIDATION; resending the same event cannot succeed.
package ingestreject

import "fmt"

// Rejection is a validation failure of one event.
type Rejection struct {
	Reason string
	Detail string
}

func (r *Rejection) Error() string { return fmt.Sprintf("%s: %s", r.Reason, r.Detail) }

// New builds a *Rejection labelled reason, with Detail formatted like
// fmt.Sprintf(format, args...).
func New(reason, format string, args ...any) *Rejection {
	return &Rejection{Reason: reason, Detail: fmt.Sprintf(format, args...)}
}
