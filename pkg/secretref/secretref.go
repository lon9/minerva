// Package secretref resolves scheme-prefixed secret references such as
// "env:NAME" or "file:/path" into their values (ADR-0120 Decision 3). Callers
// store only the reference in configuration; the value is read at startup.
// Further schemes (e.g. "kms:") are added with Register without changing
// callers (ADR-0120 Decision 4).
package secretref

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
)

// ErrInvalidRef reports a reference that is malformed, uses an unknown
// scheme, or resolves to an empty value. Errors never include the value.
var ErrInvalidRef = errors.New("secretref: invalid secret reference")

// SchemeFunc resolves the part of a reference after "<scheme>:".
type SchemeFunc func(ctx context.Context, target string) (string, error)

// Resolver resolves references by scheme.
type Resolver struct {
	mu      sync.RWMutex
	schemes map[string]SchemeFunc
}

// NewResolver returns a Resolver with the built-in "env" and "file" schemes.
func NewResolver() *Resolver {
	r := &Resolver{schemes: map[string]SchemeFunc{}}
	r.Register("env", resolveEnv)
	r.Register("file", resolveFile)
	return r
}

// Register adds or replaces a scheme.
func (r *Resolver) Register(scheme string, fn SchemeFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.schemes[scheme] = fn
}

// Resolve returns the value ref points at. An unset, unreadable or empty
// value is an error so that a misconfigured secret fails at startup.
func (r *Resolver) Resolve(ctx context.Context, ref string) (string, error) {
	scheme, target, ok := strings.Cut(ref, ":")
	if !ok || scheme == "" || target == "" {
		// The ref may be a mistakenly pasted secret, so it is not echoed.
		return "", fmt.Errorf("%w: want <scheme>:<target> (env:NAME or file:/path)", ErrInvalidRef)
	}
	r.mu.RLock()
	fn, found := r.schemes[scheme]
	r.mu.RUnlock()
	if !found {
		return "", fmt.Errorf("%w: unknown scheme %q", ErrInvalidRef, scheme)
	}
	v, err := fn(ctx, target)
	if err != nil {
		return "", err
	}
	if v == "" {
		return "", fmt.Errorf("%w: %s:%s resolved to an empty value", ErrInvalidRef, scheme, target)
	}
	return v, nil
}

func resolveEnv(_ context.Context, name string) (string, error) {
	v, ok := os.LookupEnv(name)
	if !ok {
		return "", fmt.Errorf("%w: environment variable %s is not set", ErrInvalidRef, name)
	}
	return v, nil
}

func resolveFile(_ context.Context, path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%w: read %s: %v", ErrInvalidRef, path, errors.Unwrap(err))
	}
	// Mounted K8s Secrets and `echo > file` commonly end with a newline.
	return strings.TrimRight(string(b), "\r\n"), nil
}
