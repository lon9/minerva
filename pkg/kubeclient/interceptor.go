package kubeclient

import (
	"context"
	"sync"

	"connectrpc.com/connect/v2"
)

// environmentScope is satisfied by every request message that names an
// Environment inside a Project.
type environmentScope interface {
	GetProjectId() string
	GetEnvironmentId() string
}

// NewClusterInterceptor routes an environment-scoped unary request to the
// workload cluster of its Environment, for a Routed client used further down
// the handler. The lookup is attached to the context but not run: it runs on
// the first client call, which every handler makes only after authorizing the
// caller, so an unauthorized caller cannot probe which Environments exist.
// Requests that do not name both a project and an environment get no cluster
// (the lookup answers ErrNoClusterInContext, exactly as a context without one).
//
// A v2 server interceptor runs before the request is decoded, so the request
// message is picked up as the handler receives it, through the wrapped stream.
func NewClusterInterceptor(lookup EnvironmentClusterLookup) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			if spec.StreamType != connect.StreamTypeUnary {
				return next(ctx, spec, stream)
			}
			seen := &scopeStream{ServerStream: stream}
			ctx = WithClusterLookup(ctx, func(ctx context.Context) (string, error) {
				projectID, environmentID, ok := seen.scope()
				if !ok {
					return "", ErrNoClusterInContext
				}
				return lookup(ctx, projectID, environmentID)
			})
			return next(ctx, spec, seen)
		}
	}
}

// scopeStream remembers the project and environment of the request message a
// handler received.
type scopeStream struct {
	connect.ServerStream

	mu            sync.Mutex
	projectID     string
	environmentID string
}

func (s *scopeStream) Receive(msg any) error {
	if err := s.ServerStream.Receive(msg); err != nil {
		return err
	}
	if scope, ok := msg.(environmentScope); ok {
		s.mu.Lock()
		s.projectID, s.environmentID = scope.GetProjectId(), scope.GetEnvironmentId()
		s.mu.Unlock()
	}
	return nil
}

func (s *scopeStream) scope() (projectID, environmentID string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.projectID, s.environmentID, s.projectID != "" && s.environmentID != ""
}
