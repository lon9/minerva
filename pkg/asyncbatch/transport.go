package asyncbatch

import (
	"context"
	"errors"
)

// Transport carries one batch to the peer. It is the seam that keeps gRPC (or
// any wire format) out of Client's queueing and retry logic. Each caller
// implements it once, over its own generated proto client.
type Transport[E any] interface {
	// Send delivers events and returns the peer's answer for each, in order.
	// A non-nil error means the peer did not answer for the batch; Client
	// resends the same batch unless the error is Permanent.
	Send(ctx context.Context, events []E) ([]Result, error)
	Close() error
}

// Result is the peer's answer for one event.
type Result struct {
	// Accepted is true when the peer committed the event, false when it
	// rejected it in validation (resending cannot succeed).
	Accepted bool
	// Reason says why a rejected event was rejected; it is for logs only.
	Reason string
}

// PermanentError marks a transport failure that no resend can fix.
type PermanentError struct{ Err error }

func (e *PermanentError) Error() string { return e.Err.Error() }
func (e *PermanentError) Unwrap() error { return e.Err }

// Permanent wraps err so that Client drops the batch instead of retrying.
func Permanent(err error) error { return &PermanentError{Err: err} }

// IsPermanent reports whether err (or something it wraps) is Permanent.
func IsPermanent(err error) bool {
	var p *PermanentError
	return errors.As(err, &p)
}

// SuspectError marks a failure that a resend of the same batch may never cure
// because the batch itself could be the cause (a message over the peer's size
// limit, a handler bug on one event). Client resends a few times, then splits
// the batch to isolate the culprit.
type SuspectError struct {
	Err error
	// DropSingle says a batch of one that keeps failing this way is dropped.
	// It is false for a rate-limit answer: a lone event held up by a rate
	// limit must keep trying, not be discarded.
	DropSingle bool
}

func (e *SuspectError) Error() string { return e.Err.Error() }
func (e *SuspectError) Unwrap() error { return e.Err }

// Suspect wraps err as a SuspectError.
func Suspect(err error, dropSingle bool) error {
	return &SuspectError{Err: err, DropSingle: dropSingle}
}
