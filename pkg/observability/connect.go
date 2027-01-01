package observability

import (
	"fmt"

	"connectrpc.com/connect/v2"
	"connectrpc.com/otelconnect"
)

// NewConnectOtelInterceptor builds the server interceptor that instruments a
// Connect server with OTel spans (design doc 4章). errPrefix names the caller
// in the wrapped error, so every cmd/*/main.go's identically-shaped
// newOtelConnectInterceptor can build on this instead of its own copy.
func NewConnectOtelInterceptor(errPrefix string, opts ...otelconnect.Option) (connect.ServerInterceptor, error) {
	interceptor, err := otelconnect.NewServerInterceptor(opts...)
	if err != nil {
		return nil, fmt.Errorf("%s: build otelconnect interceptor: %w", errPrefix, err)
	}
	return interceptor, nil
}
