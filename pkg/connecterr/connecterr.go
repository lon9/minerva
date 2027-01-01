// Package connecterr holds the Connect error helpers the services share.
package connecterr

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
)

// Domain is the ErrorInfo domain every reason code of this package belongs to.
const Domain = "minerva"

// Reason codes a client can branch on without comparing message text. Add one
// only for a failure a caller can act on differently from a plain code.
const (
	// ReasonInternal marks an unexpected server fault. The error carries a
	// trace_id that finds the server log entry.
	ReasonInternal = "INTERNAL"
	// ReasonUnavailable marks a backend that could not be reached; retry.
	ReasonUnavailable = "BACKEND_UNAVAILABLE"
	// ReasonQuotaExceeded marks a request refused because a Project quota is full.
	ReasonQuotaExceeded = "QUOTA_EXCEEDED"
	// ReasonDeletionProtected marks a delete refused by deletion protection.
	ReasonDeletionProtected = "DELETION_PROTECTED"
	// ReasonStateConflict marks a request refused by the resource's current state.
	ReasonStateConflict = "STATE_CONFLICT"
)

// metadataTraceID is the ErrorInfo metadata key holding the trace id.
const metadataTraceID = "trace_id"

// Cause returns a connect error with code, whose message is err's text and whose
// cause is err. A connect v2 server sends the code and message of an *Error it
// authored and nothing of any other error, so a service that wants the client to
// read err's text builds the error here; on the server errors.Is and errors.As
// still reach err, which the audit outcome and permission checks rely on.
func Cause(code connect.Code, err error) *connect.Error {
	return connect.NewError(code, err.Error()).WithCause(err)
}

// Internal handles an error a service's connectError mapping did not
// recognise. The detail (a database or network error, say) is logged server
// side and the client gets only a generic CodeInternal, so internal
// information never reaches a caller. prefix names the service in both. A nil
// logger falls back to slog.Default().
//
// A request whose own context has ended is not a server fault: it is answered
// with the code of RequestEnded and logged at debug level, so a navigating
// browser does not fill the log with errors.
func Internal(ctx context.Context, logger *slog.Logger, prefix string, err error) error {
	if logger == nil {
		logger = slog.Default()
	}
	if code, ended := RequestEnded(ctx); ended {
		// The message matters as much as the code: an agent reads "cancelled"
		// as a person refusing.
		text := "request cancelled"
		if code == connect.CodeDeadlineExceeded {
			text = "request deadline exceeded"
		}
		logger.DebugContext(ctx, prefix+": "+text, "error", err)
		return connect.NewError(code, prefix+": "+text)
	}
	logger.ErrorContext(ctx, prefix+": unexpected error", "error", err)
	if unreachable(err) {
		return classified(ctx, prefix, connect.CodeUnavailable, "backend unavailable", ReasonUnavailable)
	}
	return classified(ctx, prefix, connect.CodeInternal, "internal error", ReasonInternal)
}

// RequestEnded reports whether the request of ctx is over, and the code that
// says why: DeadlineExceeded when its deadline passed, Canceled when the caller
// went away. A passed deadline counts even before ctx.Err() reports it, or when
// the caller's earlier timer cancelled the call first.
func RequestEnded(ctx context.Context) (connect.Code, bool) {
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return connect.CodeDeadlineExceeded, true
	}
	switch err := ctx.Err(); {
	case err == nil:
		return 0, false
	case errors.Is(err, context.DeadlineExceeded):
		return connect.CodeDeadlineExceeded, true
	}
	return connect.CodeCanceled, true
}

// Unavailable answers a failure the service already knows is a backend that
// could not be reached or did not answer (zot, say), with the same trace id and
// BACKEND_UNAVAILABLE reason Internal gives an unreachable backend. The detail
// is logged server side only. A nil logger falls back to slog.Default().
func Unavailable(ctx context.Context, logger *slog.Logger, prefix string, err error) error {
	if logger == nil {
		logger = slog.Default()
	}
	logger.ErrorContext(ctx, prefix+": backend unavailable", "error", err)
	return classified(ctx, prefix, connect.CodeUnavailable, "backend unavailable", ReasonUnavailable)
}

// classified builds the generic client-facing error: code, "<prefix>: <text>",
// the trace id when a span is active, and the reason code.
func classified(ctx context.Context, prefix string, code connect.Code, text, reason string) error {
	msg := prefix + ": " + text
	meta := map[string]string{}
	if sc := trace.SpanContextFromContext(ctx); sc.HasTraceID() {
		meta[metadataTraceID] = sc.TraceID().String()
		msg += " (trace_id=" + sc.TraceID().String() + ")"
	}
	return withInfo(connect.NewError(code, msg), reason, meta)
}

// WithReason attaches a machine-readable reason code to err (an ErrorInfo
// detail) without changing its code or message. A non-connect error or a nil
// error is returned unchanged.
func WithReason(err error, reason string) error {
	var cerr *connect.Error
	if !errors.As(err, &cerr) {
		return err
	}
	return withInfo(cerr, reason, nil)
}

func withInfo(cerr *connect.Error, reason string, meta map[string]string) error {
	detail, derr := connectproto.NewErrorDetail(&errdetails.ErrorInfo{Reason: reason, Domain: Domain, Metadata: meta})
	if derr != nil {
		return cerr
	}
	return cerr.WithDetail(detail)
}

// ReasonOf returns the reason code carried by err, or "" when it has none.
func ReasonOf(err error) string {
	if info := errorInfoOf(err); info != nil {
		return info.GetReason()
	}
	return ""
}

// TraceIDOf returns the trace id carried by err, or "" when it has none.
func TraceIDOf(err error) string {
	if info := errorInfoOf(err); info != nil {
		return info.GetMetadata()[metadataTraceID]
	}
	return ""
}

func errorInfoOf(err error) *errdetails.ErrorInfo {
	var cerr *connect.Error
	if !errors.As(err, &cerr) {
		return nil
	}
	for _, d := range cerr.Details() {
		msg, verr := connectproto.UnmarshalErrorDetail(d)
		if verr != nil {
			continue
		}
		if info, ok := msg.(*errdetails.ErrorInfo); ok && info.GetDomain() == Domain {
			return info
		}
	}
	return nil
}

// unreachable reports whether err means a backend (a workload cluster's API
// server, a database) could not be reached or did not answer in time. The
// caller may retry, so it is Unavailable rather than a server fault. The
// request's own context has already been checked by the caller.
func unreachable(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) || errors.Is(err, context.DeadlineExceeded)
}
