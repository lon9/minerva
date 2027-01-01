package observability

import "runtime/debug"

// BuildInfoVersion returns the running binary's VCS revision (e.g. a git
// commit hash) via runtime/debug.ReadBuildInfo(), for use as
// Config.ServiceVersion (design doc 3章) without each cmd/*/main.go needing
// its own -ldflags version injection. Falls back to "unknown" when build
// info or the vcs.revision setting isn't available (e.g. under `go run`).
func BuildInfoVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	for _, setting := range info.Settings {
		if setting.Key == "vcs.revision" {
			return setting.Value
		}
	}
	return "unknown"
}
