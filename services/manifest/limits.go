package manifest

import (
	"time"

	"connectrpc.com/connect/v2/connecthttp"
)

// Limits bounds what one request may ask for and how long it may take.
type Limits struct {
	MaxManifestBytes int
	MaxResources     int
	// MaxConcurrent bounds the plans and applies running at once.
	MaxConcurrent int
	// MaxConcurrentPerCaller bounds the share of them one principal holds.
	MaxConcurrentPerCaller int
	// PlanTimeout ends a plan, and the checks of an apply before it starts.
	PlanTimeout time.Duration
	// HeartbeatInterval is how often a quiet apply stream sends something.
	HeartbeatInterval time.Duration
	// MinTokenTTL is the least a token must still be valid for another resource
	// to be started: the wait for a dependency and for a Build together.
	MinTokenTTL time.Duration
	// ApplyTimeout ends a run whatever it is waiting for.
	ApplyTimeout time.Duration
	// MaxTemplates and MaxTemplateVersions bound what a Project stores.
	MaxTemplates        int
	MaxTemplateVersions int
	// PollInterval is how often a dependency or a Build is looked up. Every
	// lookup counts against the caller's own rate limit at the gateway.
	PollInterval time.Duration
}

// DefaultLimits are the limits of a manifest-admin with no overrides.
var DefaultLimits = Limits{
	MaxManifestBytes:       256 << 10,
	MaxResources:           100,
	MaxConcurrent:          8,
	MaxConcurrentPerCaller: 2,
	PlanTimeout:            time.Minute,
	HeartbeatInterval:      10 * time.Second,
	MinTokenTTL:            3 * time.Minute,
	ApplyTimeout:           10 * time.Minute,
	PollInterval:           2 * time.Second,

	MaxTemplates:        100,
	MaxTemplateVersions: 100,
}

// requestOverheadBytes is the room a request has besides the manifest.
const requestOverheadBytes = 16 << 10

// HandlerOptions refuses an oversized request before decoding it. The factor
// leaves room for the escapes of the JSON encoding.
func HandlerOptions(limits Limits) []connecthttp.Option {
	return []connecthttp.Option{connecthttp.WithReadMaxBytes(2*limits.MaxManifestBytes + requestOverheadBytes)}
}
