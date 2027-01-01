package observability

import (
	"net/http"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
)

// NewMetricsMux builds the standalone /metrics mux several cmd/* mains run on
// their own listener (design doc 15章 Phase 3), since their primary listener
// speaks gRPC only. pprofEnabled additionally mounts /debug/pprof/
// (2026-09-26 perf-testing decision), off by default since it reveals
// runtime internals.
func NewMetricsMux(pprofEnabled bool) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/metrics", MetricsHandler())
	MountPprof(mux, pprofEnabled)
	return mux
}

// NewServiceMux builds the mux the *-admin services serve on their primary
// listener: the Connect handler at path plus /metrics.
func NewServiceMux(path string, handler http.Handler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	mux.Handle("/metrics", MetricsHandler())
	return mux
}

// NewInternalMux builds the mux for an internal-only listener: the handler at
// path and nothing else (no /metrics), so it must stay off the public listener.
func NewInternalMux(path string, handler http.Handler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	return mux
}

// NewConnectServiceMux is NewServiceMux for a connect v2 server: every
// procedure registered on server, mounted with opts, plus /metrics.
func NewConnectServiceMux(server *connect.Server, opts ...connecthttp.Option) *http.ServeMux {
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server, opts...)
	mux.Handle("/metrics", MetricsHandler())
	return mux
}

// NewConnectInternalMux is NewInternalMux for connect v2 servers: the
// procedures of every server and nothing else (no /metrics), so it must stay
// off the public listener.
func NewConnectInternalMux(servers ...*connect.Server) *http.ServeMux {
	mux := http.NewServeMux()
	for _, server := range servers {
		connecthttp.Mount(mux, server)
	}
	return mux
}
