// Package connecttest runs connect v2 handlers and interceptors in a test the
// way a transport does: through a Server, with request headers carried by the
// call. A v2 handler reads the caller from its context (see pkg/caller), and a
// context carrying a call can only be made by a Server, so a test that needs a
// caller goes through here rather than constructing a context by hand.
//
// It is for tests only. Nothing in production code imports it.
package connecttest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	"google.golang.org/protobuf/types/known/emptypb"
)

// Headers builds the request headers of a call from an http.Header, the form
// the tests of pkg/caller and the services already use.
func headersInto(info *connect.CallInfo, h http.Header) {
	for key, values := range h {
		info.RequestHeader().SetValues(key, values)
	}
}

// Context returns a context whose RPC carries h as its request headers, for a
// helper under test that reads the caller from its context. The context is the
// one a handler would receive from a server: it is captured inside a call that
// the server serves for procedure.
func Context(t testing.TB, h http.Header, interceptors ...connect.ServerInterceptor) context.Context {
	t.Helper()
	return ContextWith(t, context.Background(), h, interceptors...)
}

// ContextWith is Context for a call made under base, so base's values and
// deadline reach the handler's context.
func ContextWith(t testing.TB, base context.Context, h http.Header, interceptors ...connect.ServerInterceptor) context.Context {
	t.Helper()
	h = withClientHeaders(base, h)
	var captured context.Context
	server := connect.NewServer(interceptors...)
	spec := connect.Spec{Procedure: "/connecttest.v1.Probe/Capture", StreamType: connect.StreamTypeUnary}
	server.Register(connect.Method{Spec: spec, Handler: func(ctx context.Context, _ connect.Spec, stream connect.ServerStream) error {
		captured = ctx
		return unaryEcho(stream)
	}})
	if err := Unary(context.WithoutCancel(base), server, spec.Procedure, h); err != nil {
		t.Fatalf("connecttest: capture context: %v", err)
	}
	return detach(t, captured, base)
}

// withClientHeaders adds the request headers of a client call that ctx already
// carries (set with connect.NewClientContext) to h. A header recorded on a
// message wins over one on the context.
func withClientHeaders(ctx context.Context, h http.Header) http.Header {
	info, ok := connect.CallInfoForClientContext(ctx)
	if !ok {
		return h
	}
	merged := http.Header{}
	for key, values := range info.RequestHeader().All() {
		merged[http.CanonicalHeaderKey(key)] = append([]string(nil), values...)
	}
	for key, values := range h {
		merged[key] = values
	}
	return merged
}

// ServerContext turns a context carrying a client call (connect.NewClientContext
// with request headers set) into the context a handler would receive for it, for
// an adapter that calls a server directly where a client would have gone over
// the wire. It panics if the call cannot be made, which only a broken test setup
// does.
func ServerContext(ctx context.Context) context.Context {
	var captured context.Context
	server := connect.NewServer()
	spec := connect.Spec{Procedure: "/connecttest.v1.Probe/Capture", StreamType: connect.StreamTypeUnary}
	server.Register(connect.Method{Spec: spec, Handler: func(ctx context.Context, _ connect.Spec, stream connect.ServerStream) error {
		captured = ctx
		return unaryEcho(stream)
	}})
	if err := Unary(context.WithoutCancel(ctx), server, spec.Procedure, withClientHeaders(ctx, nil)); err != nil {
		panic("connecttest: capture context: " + err.Error())
	}
	return context.WithoutCancel(captured)
}

// ServerContextFor is ServerContext for a request whose headers were recorded
// with Header: the handler context carries those as well.
func ServerContextFor(ctx context.Context, msg any) context.Context {
	if v, ok := recorded.Load(msg); ok {
		ctx, info := connect.NewClientContext(ctx)
		headersInto(info, v.(http.Header))
		return ServerContext(ctx)
	}
	return ServerContext(ctx)
}

// detach returns ctx's values (the call among them) without its cancellation,
// which ended with the capturing call, and ties the result to base's deadline
// and cancellation instead, as a handler's context ends when its caller's does.
func detach(t testing.TB, ctx, base context.Context) context.Context {
	ctx = context.WithoutCancel(ctx)
	var cancel context.CancelFunc
	if deadline, ok := base.Deadline(); ok {
		ctx, cancel = context.WithDeadline(ctx, deadline)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	if base.Err() != nil {
		// AfterFunc would cancel asynchronously; a base that is already done
		// must be seen as done by the very first read.
		cancel()
	}
	stop := context.AfterFunc(base, cancel)
	t.Cleanup(func() {
		stop()
		cancel()
	})
	return ctx
}

// Unary calls a unary procedure of server in process with h as its request
// headers, sending and answering an empty message. It returns the error the
// client sees.
func Unary(ctx context.Context, server *connect.Server, procedure string, h http.Header) error {
	spec := connect.Spec{Procedure: procedure, StreamType: connect.StreamTypeUnary}
	ctx, info := connect.NewClientContext(ctx)
	headersInto(info, h)
	client := connect.NewClient(connectinprocess.New(server))
	return client.CallUnary(ctx, spec, &emptypb.Empty{}, &emptypb.Empty{})
}

// Serve registers a unary procedure behind interceptors whose handler runs
// handle with the context the handler receives, calls it with h as the request
// headers, and returns what the client sees. handleRan reports whether the
// handler ran at all, which an interceptor test needs to prove a denial came
// before it.
func Serve(t testing.TB, procedure string, h http.Header, handle func(ctx context.Context) error, interceptors ...connect.ServerInterceptor) (handleRan bool, err error) {
	t.Helper()
	server := connect.NewServer(interceptors...)
	server.Register(connect.Method{
		Spec: connect.Spec{Procedure: procedure, StreamType: connect.StreamTypeUnary},
		Handler: func(ctx context.Context, _ connect.Spec, stream connect.ServerStream) error {
			handleRan = true
			if err := stream.Receive(&emptypb.Empty{}); err != nil {
				return err
			}
			if handle != nil {
				if err := handle(ctx); err != nil {
					return err
				}
			}
			return stream.Send(&emptypb.Empty{})
		},
	})
	err = Unary(context.Background(), server, procedure, h)
	return handleRan, err
}

// Probe is Serve with a handler that does nothing, for testing an interceptor
// on its own.
func Probe(t testing.TB, procedure string, h http.Header, interceptors ...connect.ServerInterceptor) (handlerRan bool, err error) {
	t.Helper()
	return Serve(t, procedure, h, nil, interceptors...)
}

func unaryEcho(stream connect.ServerStream) error {
	if err := stream.Receive(&emptypb.Empty{}); err != nil {
		return err
	}
	return stream.Send(&emptypb.Empty{})
}

var recorded sync.Map // request message pointer -> http.Header

// Header returns the request headers recorded for msg, creating them on first
// use. A test that builds a request and then sets who is calling writes
// connecttest.Header(req).Set(...), exactly as it set req.Header() when
// requests carried their own headers; WithRequest then makes a call that carries
// them.
func Header(msg any) http.Header {
	if h, ok := recorded.Load(msg); ok {
		return h.(http.Header)
	}
	h, _ := recorded.LoadOrStore(msg, http.Header{})
	return h.(http.Header)
}

// WithRequest returns ctx made into the context of a call that carries the
// headers recorded for msg, together with msg, so a handler call reads
// s.Method(connecttest.WithRequest(t, ctx, req)). A request with no recorded
// headers yields a call without a caller.
func WithRequest[T any](t testing.TB, ctx context.Context, msg *T) (context.Context, *T) {
	t.Helper()
	var h http.Header
	if v, ok := recorded.Load(msg); ok {
		h = v.(http.Header)
	}
	return ContextWith(t, ctx, h), msg
}

// ClientRequest is WithRequest for a call made through a client over a real
// transport: the recorded headers go on the client call, where connect v2 reads
// the request headers of an outgoing RPC, so s.Method(connecttest.ClientRequest(
// ctx, req)) reaches the server carrying them.
func ClientRequest[T any](ctx context.Context, msg *T) (context.Context, *T) {
	info, ok := connect.CallInfoForClientContext(ctx)
	if !ok {
		ctx, info = connect.NewClientContext(ctx)
	}
	if v, ok := recorded.Load(msg); ok {
		headersInto(info, v.(http.Header))
	}
	return ctx, msg
}

// ContextFor returns ctx made into the context of a call that carries the
// headers recorded for msg, for a helper that takes only a context.
func ContextFor(t testing.TB, ctx context.Context, msg any) context.Context {
	t.Helper()
	var h http.Header
	if v, ok := recorded.Load(msg); ok {
		h = v.(http.Header)
	}
	return ContextWith(t, ctx, h)
}

// ProbeServer returns a server answering each of procedures (unary,
// "/package.Service/Method") with an empty message, for a test that only needs
// to know which paths a mux routes. Reach it with RPCRequest: a routed path then
// answers 200 and an unrouted one 404.
func ProbeServer(procedures ...string) *connect.Server {
	server := connect.NewServer()
	for _, procedure := range procedures {
		server.Register(connect.Method{
			Spec:    connect.Spec{Procedure: procedure, StreamType: connect.StreamTypeUnary},
			Handler: func(_ context.Context, _ connect.Spec, stream connect.ServerStream) error { return unaryEcho(stream) },
		})
	}
	return server
}

// RPCRequest is a Connect unary request (JSON, empty message) for path.
func RPCRequest(path string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	return req
}
