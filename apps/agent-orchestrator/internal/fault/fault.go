// Package fault says what an error means for the work it ended: try again later, stop until a person
// has replaced a credential, or neither.
package fault

import (
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Kind is what to do about an error.
type Kind int

const (
	// Permanent is an error that trying again does not change.
	Permanent Kind = iota
	// Temporary is an outside service that cannot answer now.
	Temporary
	// Credential is a key or token that is not accepted. Nothing works until a person replaces it.
	Credential
)

type marked struct {
	error
	kind Kind
}

func (m marked) Unwrap() error { return m.error }

// Mark sets the kind of err. It takes precedence over the kinds of the errors err wraps.
func Mark(err error, kind Kind) error {
	if err == nil {
		return nil
	}
	return marked{err, kind}
}

// KindOf returns the kind of an error: the outermost mark, or else what its gRPC status, as the
// platform answers it, stands for.
func KindOf(err error) Kind {
	if m := (marked{}); errors.As(err, &m) {
		return m.kind
	}
	var answer interface{ GRPCStatus() *status.Status }
	if !errors.As(err, &answer) {
		return Permanent
	}
	switch answer.GRPCStatus().Code() {
	case codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted, codes.Aborted:
		return Temporary
	case codes.Unauthenticated:
		// The platform gives the application its identity and renews it: no person can. A token can be
		// exchanged only once, so after a crash the container has to wait some minutes for the next.
		return Temporary
	case codes.PermissionDenied:
		return Credential
	}
	return Permanent
}

// OfHTTPStatus is the kind of a refused HTTP request.
func OfHTTPStatus(code int) Kind {
	switch {
	case code == 401, code == 403:
		return Credential
	case code == 408, code == 429, code >= 500:
		return Temporary
	}
	return Permanent
}
