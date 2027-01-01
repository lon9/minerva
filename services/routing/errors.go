package routing

import (
	"errors"
	"fmt"
)

// ErrInvalidHostname lives in hostname.go.
var (
	// ErrInvalidArgument wraps every input-validation failure other than the hostname.
	ErrInvalidArgument = errors.New("routing: invalid argument")
	// ErrDomainNotFound means no such domain exists in the project. It is also
	// returned for a domain of another project, so ids do not leak.
	ErrDomainNotFound = errors.New("routing: custom domain not found")
	// ErrTargetNotFound means the Application or Function does not exist in the
	// environment (or the environment belongs to another project).
	ErrTargetNotFound = errors.New("routing: target not found")
	// ErrNotWebApplication means the Application is not kind=web, so it has no
	// route to attach a domain to (ADR-0085 3.).
	ErrNotWebApplication = errors.New("routing: custom domains need a kind=web application")
	// ErrHostnameBlocked means an operator blocked the hostname (design 6.).
	ErrHostnameBlocked = errors.New("routing: hostname is blocked")
	// ErrLimitExceeded means the Project or target already has as many
	// domains as it may have.
	ErrLimitExceeded = errors.New("routing: custom domain limit reached")
	// ErrRateLimited means VerifyCustomDomain was called too often for the Project.
	ErrRateLimited = errors.New("routing: too many verification requests")
	// ErrInvalidState means the domain's state does not allow the operation.
	ErrInvalidState = errors.New("routing: operation not allowed in the domain's state")
)

func invalidArgument(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidArgument, fmt.Sprintf(format, args...))
}
