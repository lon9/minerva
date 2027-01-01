package manifest

import (
	"context"

	engine "github.com/lon9/minerva/sdk/go/manifest"
)

// ServiceStates reports which services a Project still has to enable.
type ServiceStates interface {
	// DisabledServices returns those of needed that the Project can enable and
	// has not, in the order of needed.
	DisabledServices(ctx context.Context, projectID string, needed []string) ([]string, error)
}

// Backend is the control plane as one caller sees it. Every call it makes
// carries that caller's token.
type Backend struct {
	Lookup   engine.Lookup
	Finder   engine.Finder
	Executor engine.Executor
	Services ServiceStates
	Close    func()
}

// Backends builds the Backend of a token.
type Backends interface {
	ForToken(ctx context.Context, token string) (Backend, error)
}
