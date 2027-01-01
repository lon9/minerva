package project

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

const (
	// environmentHookService is the service that holds per-Environment state
	// (the Environment CRD and its Namespace) and so is told about a deleted
	// Environment (ADR-0068). It is told last: it removes the CRD, and with it the Namespace.
	environmentHookService = "application"
	// databaseHookService is told first when enabled. The Namespace deletion removes its
	// Databases without going through DeleteDatabase, so it refuses a protected one, returns the
	// quota and schedules the backups for removal before the Namespace goes (IMP-08).
	databaseHookService = "database"
	// kvHookService is told after Database and before Application: its KVStores go with the
	// Namespace without DeleteKVStore, so it returns their quota units first.
	kvHookService = "kv"
	// workspaceHookService is told before Application too, so no command runs in an Environment
	// that is going.
	workspaceHookService = "workspace"
)

// ErrEnvironmentDeletionRefused means the service holding the Environment's
// state refused the deletion (FailedPrecondition), e.g. a Database with deletion
// protection remains. The row is kept; the user fixes the cause and retries.
var ErrEnvironmentDeletionRefused = errors.New("project: environment deletion refused")

// DeletionRefusedError is ErrEnvironmentDeletionRefused with the refusing service's own words,
// for callers that show the reason without the chain of calls around it.
type DeletionRefusedError struct{ Reason string }

func (e *DeletionRefusedError) Error() string {
	return ErrEnvironmentDeletionRefused.Error() + ": " + e.Reason
}

func (e *DeletionRefusedError) Unwrap() error { return ErrEnvironmentDeletionRefused }

// usedServiceLister is the subset of *projectrepo.ServiceEnablementRepository the
// cleanup paths need: a service that was disabled keeps what it stored, so they ask
// which services the Project ever enabled (ADR-0076 Decision 5).
type usedServiceLister interface {
	ListEverEnabled(ctx context.Context, projectID string) ([]string, error)
}

// ErrEnvironmentCleanupUnavailable means a service cleaning up the Environment,
// or the cluster holding it, could not be reached. The row is kept; retry later.
var ErrEnvironmentCleanupUnavailable = errors.New("project: the Environment's cluster or a service cleaning it up is not reachable")

// EnvironmentDeletedNotifier calls the target service's idempotent
// ServiceOperatorService.OnEnvironmentDeleted at endpoint.
type EnvironmentDeletedNotifier interface {
	NotifyEnvironmentDeleted(ctx context.Context, endpoint, environmentID, projectID, clusterID string) error
}

// EnvironmentDeletionHook implements the OnEnvironmentDeleted hook of
// ADR-0068, the same shape as ADR-0030's OnProjectServiceEnabled: resolve the
// service's operator_endpoint, then notify it. Application and Database are OPT_IN; a
// project that never enabled either has nothing to clean up and is skipped.
type EnvironmentDeletionHook struct {
	enablements usedServiceLister
	endpoints   TrustedServiceEndpointResolver
	notifier    EnvironmentDeletedNotifier
}

func NewEnvironmentDeletionHook(enablements usedServiceLister, endpoints TrustedServiceEndpointResolver, notifier EnvironmentDeletedNotifier) *EnvironmentDeletionHook {
	return &EnvironmentDeletionHook{enablements: enablements, endpoints: endpoints, notifier: notifier}
}

// OnEnvironmentDeleted notifies the services that hold state of environmentID: Database first
// (when ever enabled), then Application, whose deleter removes the CRD and Namespace. A refusal or
// failure stops the sequence and is returned unswallowed, so the caller keeps the Environment
// row and the user can retry; each hook is idempotent.
func (h *EnvironmentDeletionHook) OnEnvironmentDeleted(ctx context.Context, projectID, environmentID, clusterID string) error {
	used, err := h.enablements.ListEverEnabled(ctx, projectID)
	if err != nil {
		return fmt.Errorf("project: list used services for project %s: %w", projectID, err)
	}
	for _, service := range environmentHookTargets(used) {
		endpoint, err := h.endpoints.ResolveEndpoint(ctx, service)
		if err != nil {
			return err
		}
		if err := h.notifier.NotifyEnvironmentDeleted(ctx, endpoint, environmentID, projectID, clusterID); err != nil {
			return fmt.Errorf("project: notify %s of deleted environment %s: %w", service, environmentID, err)
		}
	}
	return nil
}

// environmentHookTargets is the ordered list of services to tell. Application is told whenever
// any service that creates the Environment CRD was ever enabled, because only its deleter
// removes it.
func environmentHookTargets(used []string) []string {
	var targets []string
	for _, service := range []string{databaseHookService, kvHookService, workspaceHookService} {
		if slices.Contains(used, service) {
			targets = append(targets, service)
		}
	}
	if holdsEnvironmentState(used) {
		targets = append(targets, environmentHookService)
	}
	return targets
}

// environmentStateServices are the services that create the Environment CRD themselves
// (envs.Ensure on their first resource), so a Project that enabled any of them may have an
// Environment CRD and Namespace that only Application's deleter removes. Database counts
// because it does not require Application: without it a protected Database would go down
// unchecked. Function and config count for the same reason: without them the CRD and
// Namespace of a Function-only or config-only Environment stay behind (IMP-08, CF-33).
var environmentStateServices = map[string]bool{
	environmentHookService: true,
	"database":             true,
	kvHookService:          true,
	workspaceHookService:   true,
	"function":             true,
	"config":               true,
}

// holdsEnvironmentState reports whether a used service may keep state in the
// Environment's Namespace that Application's deleter must look at.
func holdsEnvironmentState(used []string) bool {
	return slices.ContainsFunc(used, func(s string) bool { return environmentStateServices[s] })
}
