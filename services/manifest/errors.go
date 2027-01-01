package manifest

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	engine "github.com/lon9/minerva/sdk/go/manifest"
)

// publicMessage is what the caller is told about err. A failure of the path to
// a service names internal addresses, so only its kind is given; every other
// error is a service's own answer to the caller, or a local check of the
// manifest. The forwarded token is never repeated.
func publicMessage(err error, token string) string {
	msg := err.Error()
	switch status.Code(err) {
	case codes.Unavailable, codes.Internal, codes.DeadlineExceeded, codes.DataLoss:
		// The one retryable answer a person can act on.
		if !strings.Contains(msg, "namespace is not ready") {
			msg = "a service could not be reached (" + status.Code(err).String() + "); plan and apply again"
		}
	}
	if token != "" {
		msg = strings.ReplaceAll(msg, token, "[redacted]")
	}
	return msg
}

// connectError turns an error of planning into the RPC's. A status from a
// service keeps its code; anything else is a problem with the manifest.
func connectError(ctx context.Context, err error, token string) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return connect.NewError(connect.CodeDeadlineExceeded, "manifest: the request took too long")
	}
	if ctx.Err() != nil {
		return connect.NewError(connect.CodeCanceled, "manifest: the request ended")
	}
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	code := connect.CodeInvalidArgument
	var deleting *engine.DeletingError
	if errors.As(err, &deleting) {
		code = connect.CodeFailedPrecondition
	}
	if c := status.Code(err); c != codes.Unknown && c != codes.OK {
		code = connect.Code(c)
	}
	return connect.NewError(code, "manifest: "+publicMessage(err, token))
}
