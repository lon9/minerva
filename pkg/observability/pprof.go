package observability

import (
	"net/http"
	"net/http/pprof"
)

// MountPprof registers net/http/pprof's debug handlers onto mux under
// /debug/pprof/ when enabled, mirroring MetricsHandler's "one shared func
// per concern" shape so every cmd/*/main.go opts in via its own
// <SERVICE>_PPROF_ENABLED env var instead of duplicating the registration.
// The registration uses net/http/pprof's exported handler funcs directly
// rather than its side-effect blank-import form, since that form only
// registers onto http.DefaultServeMux and each service builds its own mux.
// Disabled by default at the call site; this function has no opinion on
// that default, it only performs the registration.
func MountPprof(mux *http.ServeMux, enabled bool) {
	if !enabled {
		return
	}
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
}
