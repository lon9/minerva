package project

import (
	"context"
	"errors"
	"log/slog"
	"sort"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/svcgraph"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// GetProjectDeletion reports where a Project's deletion stands (ADR-0077
// Decision 1): its state and times, one entry per destination service with the
// stage the cascade runs it in, and the dependency edges between those
// services. A Project that is not being deleted is NotFound, the same as one
// that does not exist.
func (s *PlatformServer) GetProjectDeletion(ctx context.Context, req *projectv1.GetProjectDeletionRequest) (*projectv1.GetProjectDeletionResponse, error) {
	if err := s.requireDeletionStatusOperator(caller.RequestHeaders(ctx)); err != nil {
		return nil, err
	}
	projectID := req.GetProjectId()
	if !auditlog.ValidProjectID(projectID) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "project_id is not a valid project ID")
	}
	p, err := s.states.GetProject(ctx, projectID)
	if errors.Is(err, projectrepo.ErrNotFound) || (err == nil && p.State == projectrepo.StateActive) {
		return nil, connect.NewError(connect.CodeNotFound, "project deletion not found")
	}
	if err != nil {
		return nil, deletionStatusInternalError(projectID, "get project", err)
	}
	tasks, err := s.taskLister.ListTasks(ctx, projectID)
	if err != nil {
		return nil, deletionStatusInternalError(projectID, "list deletion tasks", err)
	}
	registered, err := s.registry.ListRegisteredServices(ctx)
	if err != nil {
		return nil, deletionStatusInternalError(projectID, "list registered services", err)
	}
	protoTasks, edges, err := deletionTasksAndEdges(tasks, registered)
	if err != nil {
		return nil, deletionStatusInternalError(projectID, "order deletion stages", err)
	}
	failed := 0
	for _, t := range tasks {
		if t.State == projectrepo.TaskFailed {
			failed++
		}
	}
	resp := &projectv1.GetProjectDeletionResponse{
		State:  projectStateToProto(p.State),
		Tasks:  protoTasks,
		Edges:  edges,
		Status: projectStatus(p, statusNow(), failed),
	}
	if p.DeleteRequestedAt != nil {
		resp.DeleteRequestTime = timestamppb.New(*p.DeleteRequestedAt)
		resp.GracePeriodExpireTime = timestamppb.New(p.DeleteRequestedAt.Add(DeletionGracePeriod))
	}
	return resp, nil
}

func (s *PlatformServer) requireDeletionStatusOperator(h caller.Headers) error {
	c, err := caller.FromHeaders(h)
	if err != nil {
		return err
	}
	if err := c.RequireOperatorOrTrustedSystemService(); err != nil {
		return err
	}
	if s.taskLister == nil || s.registry == nil {
		return connect.NewError(connect.CodeUnimplemented, "project deletion status is not enabled")
	}
	return nil
}

// deletionTasksAndEdges orders the tasks by the stage the cascade runs them in
// and returns the dependency edges whose both ends are destinations. It uses
// the same registry graph and DeletionStages as the cascade, so a registry
// cycle fails here exactly when it stops the cascade, and a service that has
// since been deregistered has no edges and lands in stage 0, as it does there.
func deletionTasksAndEdges(tasks []projectrepo.DeletionTask, registered []RegisteredService) ([]*projectv1.ProjectDeletionTask, []*projectv1.ProjectDeletionEdge, error) {
	graph := make(svcgraph.Graph, len(registered))
	for _, r := range registered {
		graph[r.Name] = r.DependsOn
	}
	names := make([]string, 0, len(tasks))
	byName := make(map[string]projectrepo.DeletionTask, len(tasks))
	for _, t := range tasks {
		names = append(names, t.ServiceName)
		byName[t.ServiceName] = t
	}
	stages, err := graph.DeletionStages(names)
	if err != nil {
		return nil, nil, err
	}
	protoTasks := make([]*projectv1.ProjectDeletionTask, 0, len(tasks))
	var edges []*projectv1.ProjectDeletionEdge
	for i, stage := range stages {
		for _, name := range stage {
			t := byName[name]
			protoTasks = append(protoTasks, &projectv1.ProjectDeletionTask{
				ServiceName: name,
				Stage:       int32(i),
				State:       deletionTaskStateToProto(t.State),
				Attempts:    int32(t.Attempts),
				LastError:   truncateUTF8(t.LastError, MaxDeletionFailureReasonBytes),
				UpdateTime:  timestamppb.New(t.UpdatedAt),
				SkippedBy:   t.SkippedBy,
				SkipReason:  truncateUTF8(t.SkipReason, MaxDeletionFailureReasonBytes),
			})
			for _, e := range graph[name] {
				if _, ok := byName[e.To]; ok {
					edges = append(edges, &projectv1.ProjectDeletionEdge{FromService: name, ToService: e.To, Kind: edgeKindToProto(e.Kind)})
				}
			}
		}
	}
	sort.SliceStable(edges, func(i, j int) bool {
		if edges[i].FromService != edges[j].FromService {
			return edges[i].FromService < edges[j].FromService
		}
		return edges[i].ToService < edges[j].ToService
	})
	return protoTasks, edges, nil
}

func deletionTaskStateToProto(s projectrepo.TaskState) projectv1.ProjectDeletionTaskState {
	switch s {
	case projectrepo.TaskPending:
		return projectv1.ProjectDeletionTaskState_PROJECT_DELETION_TASK_STATE_PENDING
	case projectrepo.TaskInProgress:
		return projectv1.ProjectDeletionTaskState_PROJECT_DELETION_TASK_STATE_IN_PROGRESS
	case projectrepo.TaskDone:
		return projectv1.ProjectDeletionTaskState_PROJECT_DELETION_TASK_STATE_DONE
	case projectrepo.TaskFailed:
		return projectv1.ProjectDeletionTaskState_PROJECT_DELETION_TASK_STATE_FAILED
	case projectrepo.TaskSkipped:
		return projectv1.ProjectDeletionTaskState_PROJECT_DELETION_TASK_STATE_SKIPPED
	default:
		return projectv1.ProjectDeletionTaskState_PROJECT_DELETION_TASK_STATE_UNSPECIFIED
	}
}

func edgeKindToProto(k svcgraph.Kind) projectv1.ProjectDeletionEdgeKind {
	switch k {
	case svcgraph.Hard:
		return projectv1.ProjectDeletionEdgeKind_PROJECT_DELETION_EDGE_KIND_HARD
	case svcgraph.Soft:
		return projectv1.ProjectDeletionEdgeKind_PROJECT_DELETION_EDGE_KIND_SOFT
	case svcgraph.Cleanup:
		return projectv1.ProjectDeletionEdgeKind_PROJECT_DELETION_EDGE_KIND_CLEANUP
	default:
		return projectv1.ProjectDeletionEdgeKind_PROJECT_DELETION_EDGE_KIND_UNSPECIFIED
	}
}

// deletionStatusInternalError logs the cause and returns a message that does
// not leak it.
func deletionStatusInternalError(projectID, what string, err error) error {
	slog.Error("project: deletion status", "project_id", projectID, "step", what, "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}

// deletionListStates are the states ListProjectDeletions covers when the
// request names none: every state a deletion passes through.
var deletionListStates = []projectrepo.ProjectState{projectrepo.StateDeleteRequested, projectrepo.StateDeleting, projectrepo.StateDeleted}

const (
	defaultDeletionListPageSize = 50
	maxDeletionListPageSize     = 200
)

// ListProjectDeletions lists the Projects being deleted, each with its tasks
// counted per state (ADR-0077 Decision 1), so an operator can spot a Project
// stuck on a FAILED task before opening GetProjectDeletion.
func (s *PlatformServer) ListProjectDeletions(ctx context.Context, req *projectv1.ListProjectDeletionsRequest) (*projectv1.ListProjectDeletionsResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireOperatorOrTrustedSystemService(); err != nil {
		return nil, err
	}
	if s.summaryLister == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "project deletion list is not enabled")
	}
	states, err := deletionListFilter(req.GetStateFilter())
	if err != nil {
		return nil, err
	}
	pageSize := clampPageSize(int(req.GetPageSize()), defaultDeletionListPageSize, maxDeletionListPageSize)
	summaries, next, err := s.summaryLister.ListDeletions(ctx, states, pageSize, req.GetPageToken())
	if errors.Is(err, projectrepo.ErrInvalidPageToken) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "page_token is not valid")
	}
	if err != nil {
		return nil, deletionStatusInternalError("", "list project deletions", err)
	}
	resp := &projectv1.ListProjectDeletionsResponse{NextPageToken: next}
	for _, d := range summaries {
		resp.Deletions = append(resp.Deletions, deletionSummaryToProto(d))
	}
	return resp, nil
}

// deletionListFilter maps the request's state filter to repository states. An
// empty filter means every deletion state; ACTIVE (not a deletion) and
// UNSPECIFIED are rejected.
func deletionListFilter(filter []projectv1.ProjectState) ([]projectrepo.ProjectState, error) {
	if len(filter) == 0 {
		return deletionListStates, nil
	}
	states := make([]projectrepo.ProjectState, 0, len(filter))
	for _, f := range filter {
		var st projectrepo.ProjectState
		switch f {
		case projectv1.ProjectState_PROJECT_STATE_DELETE_REQUESTED:
			st = projectrepo.StateDeleteRequested
		case projectv1.ProjectState_PROJECT_STATE_DELETING:
			st = projectrepo.StateDeleting
		case projectv1.ProjectState_PROJECT_STATE_DELETED:
			st = projectrepo.StateDeleted
		default:
			return nil, connect.NewError(connect.CodeInvalidArgument, "state_filter must be DELETE_REQUESTED, DELETING or DELETED")
		}
		states = append(states, st)
	}
	return states, nil
}

func deletionSummaryToProto(d projectrepo.DeletionSummary) *projectv1.ProjectDeletionSummary {
	out := &projectv1.ProjectDeletionSummary{
		ProjectId: d.ID,
		Name:      d.Name,
		State:     projectStateToProto(d.State),
		Status:    projectStatus(projectrepo.Project{State: d.State, DeleteRequestedAt: d.DeleteRequestedAt}, statusNow(), d.Counts.Failed),
		TaskCounts: &projectv1.ProjectDeletionTaskCounts{
			Pending:    int32(d.Counts.Pending),
			InProgress: int32(d.Counts.InProgress),
			Done:       int32(d.Counts.Done),
			Failed:     int32(d.Counts.Failed),
			Skipped:    int32(d.Counts.Skipped),
		},
	}
	if d.DeleteRequestedAt != nil {
		out.DeleteRequestTime = timestamppb.New(*d.DeleteRequestedAt)
		out.GracePeriodExpireTime = timestamppb.New(d.DeleteRequestedAt.Add(DeletionGracePeriod))
	}
	return out
}
