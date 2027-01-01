package project

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/db/projectrepo"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

// EnvironmentSuspender stops or resumes every workload of one Environment (DES-20). The
// Environment CRD lives in the workload cluster, so the call goes through Application Service,
// which already writes it.
type EnvironmentSuspender interface {
	SetEnvironmentSuspended(ctx context.Context, projectID, environmentID, clusterID string, suspended bool) error
}

type applicationSuspendClient interface {
	SetEnvironmentSuspended(ctx context.Context, in *applicationv1.SetEnvironmentSuspendedRequest, opts ...grpc.CallOption) (*applicationv1.SetEnvironmentSuspendedResponse, error)
}

// ApplicationEnvironmentSuspender suspends over Application Service's internal
// ApplicationPlatformService.
type ApplicationEnvironmentSuspender struct{ client applicationSuspendClient }

func NewApplicationEnvironmentSuspender(c applicationSuspendClient) *ApplicationEnvironmentSuspender {
	return &ApplicationEnvironmentSuspender{client: c}
}

func (r *ApplicationEnvironmentSuspender) SetEnvironmentSuspended(ctx context.Context, projectID, environmentID, clusterID string, suspended bool) error {
	_, err := r.client.SetEnvironmentSuspended(ctx, &applicationv1.SetEnvironmentSuspendedRequest{
		ProjectId: projectID, EnvironmentId: environmentID, ClusterId: clusterID, Suspended: suspended,
	})
	return err
}

// WithEnvironmentSuspend makes DeleteProject stop the Project's workloads and UndeleteProject
// start them again (DES-20). Without it a deletion request leaves the workloads running.
func WithEnvironmentSuspend(r EnvironmentSuspender) ServerOption {
	return func(s *Server) { s.suspender = r }
}

// setProjectSuspended applies the flag to every Environment of the Project. One unreachable
// cluster must not leave the others running, so every Environment is tried and the failures are
// joined. The caller reports the failure and the user repeats the command: both RequestDeletion
// and the undelete retry in UndeleteProject are idempotent.
func (s *Server) setProjectSuspended(ctx context.Context, projectID string, suspended bool) error {
	if s.suspender == nil {
		return nil
	}
	environments, err := s.environments.ListEnvironments(ctx, projectID, "")
	if err != nil {
		s.logger.ErrorContext(ctx, "project: list environments to suspend failed", slog.String("project_id", projectID), slog.Any("error", err))
		return err
	}
	var errs []error
	for _, e := range environments {
		if err := s.suspender.SetEnvironmentSuspended(ctx, projectID, e.ID, e.ClusterID, suspended); err != nil {
			s.logger.ErrorContext(ctx, "project: set environment suspended failed",
				slog.String("project_id", projectID), slog.String("environment_id", e.ID), slog.Bool("suspended", suspended), slog.Any("error", err))
			errs = append(errs, fmt.Errorf("environment %s: %w", e.ID, err))
		}
	}
	return errors.Join(errs...)
}

// suspendFailure is the answer when the state change was stored but the workloads could not be
// stopped or started. It names the repeatable fix instead of hiding behind INTERNAL.
func suspendFailure(action string) error {
	return connect.Errorf(connect.CodeUnavailable, "%s, but its workloads could not be updated on every cluster; run the command again", action)
}

// restoredAfterRetry reports the Project when an undelete finds it ACTIVE already: the first
// attempt restored it and then failed to resume the workloads, so the retry only has to finish
// the resume. Any other state keeps the original error (a DELETING Project must not come back).
func (s *Server) restoredAfterRetry(ctx context.Context, projectID string, undeleteErr error) (projectrepo.Project, bool) {
	if s.suspender == nil || !errors.Is(undeleteErr, projectrepo.ErrInvalidState) {
		return projectrepo.Project{}, false
	}
	p, err := s.projects.GetProject(ctx, projectID)
	if err != nil || p.State != projectrepo.StateActive {
		return projectrepo.Project{}, false
	}
	return p, true
}
