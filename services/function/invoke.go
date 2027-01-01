package function

import (
	"context"
	"errors"
	"strings"
	"time"

	"golang.org/x/net/http/httpguts"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// Limits on what InvokeFunction accepts and returns (ADR-0113 Decision 4).
const (
	// MaxInvokeRequestBodyBytes stays below Traefik's request body limit
	// (10 MiB) so the gateway never rejects what this RPC let through.
	MaxInvokeRequestBodyBytes  = 1 << 20
	MaxInvokeResponseBodyBytes = 1 << 20

	maxInvokeRequestHeaders      = 50
	maxInvokeRequestHeaderBytes  = 16 << 10
	maxInvokeResponseHeaders     = 100
	maxInvokeResponseHeaderBytes = 64 << 10
	maxInvokePathBytes           = 4096

	// invokeColdStartMargin is added to the Function's own timeout so a cold
	// start does not eat into the time the handler is allowed to run.
	invokeColdStartMargin = 30 * time.Second
	// maxInvokeTimeout is Function.spec.timeoutSeconds' ceiling (five minutes).
	maxInvokeTimeout = 300 * time.Second
	// defaultFunctionTimeout mirrors Function.spec.timeoutSeconds' default.
	defaultFunctionTimeout = 30 * time.Second
)

// ErrInvokeUnavailable means this deployment has no invoke endpoint configured
// (FUNCTION_ADMIN_INVOKE_ADDR is unset).
var ErrInvokeUnavailable = errors.New("function: invoking functions is not enabled on this deployment")

// ErrNotInvocable means the Function has no public hostname yet.
var ErrNotInvocable = errors.New("function: the function has no public endpoint yet")

// ErrInvokeTimeout means the Function did not answer within the call's deadline.
var ErrInvokeTimeout = errors.New("function: the function did not respond in time")

// ErrInvokeFailed means the request could not be delivered to the Function's
// public endpoint (connection or TLS failure).
var ErrInvokeFailed = errors.New("function: could not reach the function's public endpoint")

// ErrInvokeUnauthenticated means the caller sent no bearer token to forward to
// a Function that requires IAM authentication.
var ErrInvokeUnauthenticated = errors.New("function: a bearer token is required to invoke an IAM-protected function")

// InvokeInput is one request to a Function's public endpoint.
type InvokeInput struct {
	Method  string
	Path    string
	Headers map[string]string
	Body    []byte
	// Hostname is Function.status.hostname: the only host a request is sent to.
	Hostname string
	// Authorization is the full Authorization header value to forward; empty
	// sends none (PUBLIC functions).
	Authorization string
	Timeout       time.Duration
}

// InvokeResult is the Function's answer.
type InvokeResult struct {
	StatusCode int
	Headers    map[string]string
	Body       []byte
	Truncated  bool
	Duration   time.Duration
}

// Invoker delivers an InvokeInput to a Function's public endpoint.
type Invoker interface {
	Invoke(ctx context.Context, in InvokeInput) (InvokeResult, error)
}

var allowedInvokeMethods = map[string]bool{
	"GET": true, "HEAD": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "OPTIONS": true,
}

// ignoredInvokeHeaders are never taken from the caller: the RPC owns
// Authorization and Host, the transport owns framing, and X-Minerva-* is the
// gateway's identity channel.
var ignoredInvokeHeaders = map[string]bool{
	"host": true, "authorization": true, "content-length": true, "transfer-encoding": true,
	"connection": true, "keep-alive": true, "proxy-authorization": true, "proxy-authenticate": true,
	"proxy-connection": true, "te": true, "trailer": true, "upgrade": true,
}

// validateInvokeRequest checks method, path, headers and body, and returns the
// headers that survive (ignored ones dropped).
func validateInvokeRequest(method, path string, headers map[string]string, body []byte) (map[string]string, error) {
	if !allowedInvokeMethods[method] {
		return nil, invalidArgument("method must be one of GET, HEAD, POST, PUT, PATCH, DELETE or OPTIONS")
	}
	if err := validateInvokePath(path); err != nil {
		return nil, err
	}
	if len(body) > MaxInvokeRequestBodyBytes {
		return nil, invalidArgument("body must be at most %d bytes", MaxInvokeRequestBodyBytes)
	}
	if len(headers) > maxInvokeRequestHeaders {
		return nil, invalidArgument("at most %d headers are allowed", maxInvokeRequestHeaders)
	}
	kept := make(map[string]string, len(headers))
	total := 0
	for name, value := range headers {
		if !httpguts.ValidHeaderFieldName(name) {
			return nil, invalidArgument("invalid header name %q", name)
		}
		if !httpguts.ValidHeaderFieldValue(value) {
			return nil, invalidArgument("invalid value for header %q", name)
		}
		total += len(name) + len(value)
		if total > maxInvokeRequestHeaderBytes {
			return nil, invalidArgument("headers must be at most %d bytes in total", maxInvokeRequestHeaderBytes)
		}
		lower := strings.ToLower(name)
		if ignoredInvokeHeaders[lower] || strings.HasPrefix(lower, "x-minerva-") {
			continue
		}
		kept[name] = value
	}
	return kept, nil
}

// validateInvokePath accepts only an absolute path with an optional query: no
// scheme, host, userinfo or fragment can be smuggled in.
func validateInvokePath(path string) error {
	if path == "" || path[0] != '/' || strings.HasPrefix(path, "//") {
		return invalidArgument("path must start with a single \"/\"")
	}
	if len(path) > maxInvokePathBytes {
		return invalidArgument("path must be at most %d bytes", maxInvokePathBytes)
	}
	for i := 0; i < len(path); i++ {
		if c := path[i]; c <= ' ' || c == 0x7f || c == '#' || c == '\\' {
			return invalidArgument("path contains a forbidden character")
		}
	}
	return nil
}

// invokeTimeout is the Function's own timeout plus a cold-start margin, capped
// at the platform maximum.
func invokeTimeout(fn *paasv1beta1.Function) time.Duration {
	t := defaultFunctionTimeout
	if fn.Spec.TimeoutSeconds > 0 {
		t = time.Duration(fn.Spec.TimeoutSeconds) * time.Second
	}
	return min(t+invokeColdStartMargin, maxInvokeTimeout)
}

// bearerFor returns the Authorization value to forward: the caller's own token
// for an IAM Function, nothing for a PUBLIC one.
func bearerFor(fn *paasv1beta1.Function, authorization string) (string, error) {
	if fn.Spec.Invocation.Auth == paasv1beta1.FunctionAuthPublic {
		return "", nil
	}
	if !strings.HasPrefix(strings.ToLower(authorization), "bearer ") {
		return "", ErrInvokeUnauthenticated
	}
	return authorization, nil
}
